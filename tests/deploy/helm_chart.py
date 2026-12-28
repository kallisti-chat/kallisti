"""Check image-pull references using Helm's render and schema validation."""

import copy
import json
import subprocess
import tempfile
import unittest
from pathlib import Path

import yaml

CHART = Path(__file__).resolve().parents[2] / "deploy/kubernetes/chart"
FIXTURE = CHART / "ci/values.yaml"


def template(references=None, *, use_fixture=True):
    command = ["helm", "template", "kallisti", str(CHART), "-n", "kallisti-test"]
    if use_fixture:
        command.extend(["-f", str(FIXTURE)])
    if references is not None:
        command.extend(["--set-json", "imagePullSecrets=" + json.dumps(references)])
    return subprocess.run(command, text=True, capture_output=True, check=False)


class ReleaseImagesTest(unittest.TestCase):
    def test_release_defaults_and_image_overrides(self):
        metadata = yaml.safe_load((CHART / "Chart.yaml").read_text())
        defaults = yaml.safe_load((CHART / "values.yaml").read_text())
        fixture = yaml.safe_load(FIXTURE.read_text())
        overrides = fixture.pop("images")
        for images in (defaults["images"], overrides):
            with self.subTest(images=images), tempfile.NamedTemporaryFile(mode="w", suffix=".yaml") as values:
                settings = copy.deepcopy(fixture)
                if images is overrides:
                    settings["images"] = images
                yaml.safe_dump(settings, values)
                values.flush()
                rendered = subprocess.run(
                    ["helm", "template", "kallisti", str(CHART), "-f", values.name],
                    text=True, capture_output=True, check=False,
                )
                self.assertEqual(rendered.returncode, 0, rendered.stderr)
                deployment = next(item for item in yaml.safe_load_all(rendered.stdout)
                                  if item["kind"] == "Deployment")
                containers = {c["name"]: c["image"] for c in
                              deployment["spec"]["template"]["spec"]["containers"]}
                self.assertEqual(containers["kallisti"], images["app"])
                self.assertEqual(containers["cert-sync"], images["certSync"])
        self.assertEqual(defaults["images"]["app"],
                         "ghcr.io/kallisti-chat/kallisti:" + metadata["appVersion"])
        self.assertEqual(defaults["images"]["certSync"],
                         "ghcr.io/kallisti-chat/kallisti-cert-sync:" + metadata["appVersion"])


class ImagePullSecretsTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        baseline = template()
        if baseline.returncode != 0:
            raise RuntimeError(baseline.stderr)
        cls.baseline = list(yaml.safe_load_all(baseline.stdout))
        cls.deployment = next(
            item for item in cls.baseline if item["kind"] == "Deployment"
        )

    def check_references(self, references):
        rendered = template(references)
        self.assertEqual(rendered.returncode, 0, rendered.stderr)
        objects = list(yaml.safe_load_all(rendered.stdout))
        self.assertEqual(
            [item["kind"] for item in objects], [item["kind"] for item in self.baseline]
        )
        self.assertFalse(
            any(item["kind"] in ("Secret", "ServiceAccount") for item in objects)
        )
        deployment = next(item for item in objects if item["kind"] == "Deployment")
        pod = deployment["spec"]["template"]["spec"]
        self.assertNotIn("imagePullSecrets", deployment["spec"])
        self.assertTrue(
            all("imagePullSecrets" not in container for container in pod["containers"])
        )
        self.assertEqual(
            [container["name"] for container in pod["containers"]],
            ["kallisti", "caddy", "cert-sync"],
        )
        self.assertFalse(pod["automountServiceAccountToken"])
        if references:
            self.assertEqual(pod["imagePullSecrets"], references)
        else:
            self.assertNotIn("imagePullSecrets", pod)
        unchanged = copy.deepcopy(deployment)
        unchanged["spec"]["template"]["spec"].pop("imagePullSecrets", None)
        self.assertEqual(unchanged, self.deployment)
        for original, current in zip(self.baseline, objects):
            if original["kind"] != "Deployment":
                self.assertEqual(current, original)

    def test_empty_and_multiple_references(self):
        self.assertNotIn(
            "imagePullSecrets", self.deployment["spec"]["template"]["spec"]
        )
        self.check_references([])
        self.check_references([{"name": "regcred"}])
        self.check_references([{"name": "regcred"}, {"name": "other-registry"}])

    def test_invalid_references(self):
        for references in (
            "regcred",
            ["regcred"],
            [{}],
            [{"name": ""}],
            [{"name": "   "}],
            [{"name": "Invalid_Name"}],
            [{"name": "bad..name"}],
            [{"name": "regcred", "password": "no"}],
        ):
            with self.subTest(references=references):
                rendered = template(references)
                self.assertNotEqual(rendered.returncode, 0)
                self.assertIn("imagePullSecrets", rendered.stderr)

    def test_default_values_still_fail(self):
        rendered = template(use_fixture=False)
        self.assertNotEqual(rendered.returncode, 0)
        self.assertIn("Set host", rendered.stderr)


class CertSyncMountTest(unittest.TestCase):
    def test_sees_only_the_certificate_folder(self):
        rendered = template()
        self.assertEqual(rendered.returncode, 0, rendered.stderr)
        deployment = next(item for item in yaml.safe_load_all(rendered.stdout)
                          if item["kind"] == "Deployment")
        pod = deployment["spec"]["template"]["spec"]
        inits = pod.get("initContainers", [])
        containers = {c["name"]: c for c in inits + pod["containers"]}
        app, copier = containers["kallisti"], containers["cert-sync"]

        def app_data(container):
            return [m for m in container["volumeMounts"] if m["name"] == "app-data"]

        with self.subTest("mount"):
            self.assertEqual(app_data(copier), [{
                "name": "app-data", "mountPath": "/app-data/mumble-tls", "subPath": "mumble-tls"}])
        # The kubelet would make a missing folder as root, and cert-sync could not use it.
        with self.subTest("folder made first, not by the cert-sync image"):
            self.assertEqual([c["name"] for c in inits], ["cert-dir"])
            maker = inits[0]
            self.assertEqual(maker["image"], app["image"])
            self.assertEqual(maker["securityContext"], app["securityContext"])
            self.assertEqual(maker["command"], ["mkdir", "-p", "/data/mumble-tls"])
            self.assertEqual(app_data(maker), app_data(app))
            # A namespace with a ResourceQuota refuses the pod without them.
            self.assertTrue(maker["resources"])


class PrivateRoomMediaTest(unittest.TestCase):
    def test_opt_in_only(self):
        for value, enabled in (("false", False), ("true", True)):
            with self.subTest(value=value):
                rendered = subprocess.run(
                    ["helm", "template", "kallisti", str(CHART), "-f", str(FIXTURE),
                     "--set", "experimentalPrivateRoomMedia=" + value],
                    text=True, capture_output=True, check=False,
                )
                self.assertEqual(rendered.returncode, 0, rendered.stderr)
                deployment = next(item for item in yaml.safe_load_all(rendered.stdout)
                                  if item["kind"] == "Deployment")
                containers = deployment["spec"]["template"]["spec"]["containers"]
                for container in containers:
                    flags = [entry for entry in container.get("env", [])
                             if entry["name"] == "EXPERIMENTAL_PRIVATE_ROOM_MEDIA"]
                    expected = ([{"name": "EXPERIMENTAL_PRIVATE_ROOM_MEDIA", "value": "1"}]
                                if enabled and container["name"] == "kallisti" else [])
                    self.assertEqual(flags, expected)

    def test_no_signed_links(self):
        for media, unsigned, expected in (("true", "true", ["1"]), ("true", "false", []), ("false", "true", [])):
            with self.subTest(media=media, unsigned=unsigned):
                rendered = subprocess.run(
                    ["helm", "template", "kallisti", str(CHART), "-f", str(FIXTURE),
                     "--set", "experimentalPrivateRoomMedia=" + media,
                     "--set", "privateRoomMediaNoSignedLinks=" + unsigned],
                    text=True, capture_output=True, check=False,
                )
                self.assertEqual(rendered.returncode, 0, rendered.stderr)
                deployment = next(item for item in yaml.safe_load_all(rendered.stdout)
                                  if item["kind"] == "Deployment")
                kallisti = next(c for c in deployment["spec"]["template"]["spec"]["containers"]
                                if c["name"] == "kallisti")
                self.assertEqual([e["value"] for e in kallisti.get("env", [])
                                  if e["name"] == "PRIVATE_ROOM_MEDIA_NO_SIGNED_LINKS"], expected)

    def test_rejects_string_boolean(self):
        rendered = subprocess.run(
            ["helm", "template", "kallisti", str(CHART), "-f", str(FIXTURE),
             "--set-string", "experimentalPrivateRoomMedia=false"],
            text=True, capture_output=True, check=False,
        )
        self.assertNotEqual(rendered.returncode, 0)
        self.assertIn("experimentalPrivateRoomMedia", rendered.stderr)


class LoopbackListenerTest(unittest.TestCase):
    def test_app_listens_and_is_probed_on_loopback(self):
        rendered = template()
        self.assertEqual(rendered.returncode, 0, rendered.stderr)
        deployment = next(item for item in yaml.safe_load_all(rendered.stdout)
                          if item["kind"] == "Deployment")
        containers = deployment["spec"]["template"]["spec"]["containers"]
        for container in containers:
            addresses = [entry for entry in container.get("env", [])
                         if entry["name"] == "LISTEN_ADDR"]
            expected = ([{"name": "LISTEN_ADDR", "value": "127.0.0.1"}]
                        if container["name"] == "kallisti" else [])
            self.assertEqual(addresses, expected)
        app = next(c for c in containers if c["name"] == "kallisti")
        for name, path in (("startupProbe", "/healthz"), ("readinessProbe", "/healthz"),
                           ("livenessProbe", "/")):
            with self.subTest(probe=name):
                probe = app[name]
                self.assertNotIn("httpGet", probe)
                self.assertNotIn("tcpSocket", probe)
                self.assertEqual(probe["exec"]["command"],
                                 ["wget", "-q", "-Y", "off", "-T", "4", "-O", "/dev/null",
                                  "http://127.0.0.1:8080" + path])
                self.assertGreater(probe["timeoutSeconds"], 4)


class CaddyProbesTest(unittest.TestCase):
    # Not httpGet on port 80: the kubelet follows the redirect to HTTPS on
    # the pod's address, which has no certificate.
    def test_caddy_probes_do_not_need_a_certificate(self):
        rendered = template()
        self.assertEqual(rendered.returncode, 0, rendered.stderr)
        deployment = next(item for item in yaml.safe_load_all(rendered.stdout)
                          if item["kind"] == "Deployment")
        caddy = next(c for c in deployment["spec"]["template"]["spec"]["containers"]
                     if c["name"] == "caddy")
        for name in ("readinessProbe", "livenessProbe"):
            with self.subTest(probe=name):
                probe = caddy[name]
                self.assertNotIn("httpGet", probe)
                self.assertEqual(probe["exec"]["command"],
                                 ["wget", "-q", "-Y", "off", "-T", "4", "-O", "/dev/null",
                                  "http://127.0.0.1:2019/config/"])
                self.assertGreater(probe["timeoutSeconds"], 4)


if __name__ == "__main__":
    unittest.main()
