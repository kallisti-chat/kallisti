#!/bin/sh
# Offline checks: the Compose files run Kallisti as PUID:PGID (default
# 1000:1000) and without capabilities.
set -eu
cd "$(dirname "$0")/../.."

unset PUID PGID
# Empty means the default, also when deploy/.env sets them.
export MUMBLE_CERT_FILE='' MUMBLE_KEY_FILE=''
export DOMAIN=chat.example.org PROXY_NETWORK=proxy MUMBLE_HOST=murmur.example.org
user_of() { docker compose -f "$1" config --format json | python3 -c 'import json,sys; print(json.load(sys.stdin)["services"]["kallisti"]["user"])'; }

for file in deploy/compose.yml deploy/compose.behind-proxy.yml deploy/compose.murmur.yml; do
  [ "$(user_of "$file")" = "1000:1000" ] || { echo "$file: default user is not 1000:1000" >&2; exit 1; }
  [ "$(PUID=1234 PGID=5678 user_of "$file")" = "1234:5678" ] || { echo "$file: PUID/PGID not used" >&2; exit 1; }
  docker compose -f "$file" config --format json | python3 -c '
import json,sys
app = json.load(sys.stdin)["services"]["kallisti"]
assert app["cap_drop"] == ["ALL"], "The app needs no capabilities"
assert not app.get("cap_add"), "The app needs no capabilities"
' || { echo "$file: the app keeps capabilities" >&2; exit 1; }
done
for file in deploy/compose.yml deploy/compose.murmur.yml; do
  docker compose -f "$file" config --format json | python3 -c '
import json,sys
services = json.load(sys.stdin)["services"]
caddy = services["caddy"]
assert caddy["cap_drop"] == ["ALL"]
assert set(caddy["cap_add"]) == {"NET_BIND_SERVICE", "DAC_OVERRIDE"}
assert not caddy.get("user"), "Keep existing Caddy storage ownership"
if "cert-sync" in services:
    copier = services["cert-sync"]
    assert copier["cap_drop"] == ["ALL"]
    assert set(copier["cap_add"]) == {"CHOWN", "DAC_OVERRIDE", "FOWNER"}
    assert not copier.get("user"), "The copier must publish for arbitrary PUID:PGID"
'
done
# cert-sync gets a volume of its own, which the app can only read, and never the
# app's data. It hands the copies to the user the app runs as.
PUID=1234 PGID=5678 docker compose -f deploy/compose.yml config --format json | python3 -c '
import json,sys
services = json.load(sys.stdin)["services"]
app, copier = services["kallisti"], services["cert-sync"]
mounts = lambda service: {(m["source"], m["target"], m.get("read_only", False)) for m in service["volumes"]}
assert mounts(copier) == {("caddy-data", "/caddy-data", True), ("mumble-certs", "/certs", False)}, "cert-sync mounts more than it needs"
assert ("mumble-certs", "/certs", True) in mounts(app), "the app needs the copies, read-only"
assert app["environment"]["MUMBLE_CERT_FILE"] == "/certs/mumble-tls/current/mumble.crt"
assert app["environment"]["MUMBLE_KEY_FILE"] == "/certs/mumble-tls/current/mumble.key"
env = copier["environment"]
assert (env["APP_DATA_DIR"], env["PUID"], env["PGID"]) == ("/certs", "1234", "5678"), "PUID/PGID not used"
' || { echo "deploy/compose.yml: cert-sync is not limited to its own volume" >&2; exit 1; }
# Without cert-sync, the place of a certificate of your own stays the same.
docker compose -f deploy/compose.behind-proxy.yml config --format json | python3 -c '
import json,sys
env = json.load(sys.stdin)["services"]["kallisti"]["environment"]
assert env["MUMBLE_CERT_FILE"] == "/data/mumble-tls/current/mumble.crt"
assert env["MUMBLE_KEY_FILE"] == "/data/mumble-tls/current/mumble.key"
'
grep -q 'adduser -D -H -u 1000 -G kallisti kallisti' Dockerfile || { echo "Dockerfile: the user's id is not fixed at 1000" >&2; exit 1; }
echo ok
