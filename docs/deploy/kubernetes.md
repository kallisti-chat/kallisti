# Kubernetes deployment

> **Deprecated: the Helm chart is no longer maintained.** It stays at Kallisti 0.15.0, and a later release removes it. For a new installation, use [Docker Compose](../install-docker.md) or [the binary](../install-binary.md). If you run the chart today, see [Moving your data](#moving-your-data).

The [Helm chart and prerequisites](../../deploy/kubernetes/README.md) describe a **reusable template**, not a live deployment. The chart defaults to the published Kallisti v0.15.0 application and certificate-copier images; cluster-specific host, storage, resources, Secret and backup settings must still be supplied. The chart therefore refuses to render with default values. Do not use its test-only values file for a real release.

## How it runs

A single Recreate Deployment contains Kallisti, Caddy and a certificate copier. One LoadBalancer Service must expose TCP 80/443 and TCP+UDP 64738 on the same external address. Set one public DNS name to that address. Caddy obtains HTTPS, serves HTTP and WebSocket connections to Kallisti on localhost, and stores certificates on its own persistent volume. The copier reads that volume and writes validated key pairs to the app volume's `mumble-tls` folder, the only part of that volume it mounts (an init container makes the folder first); it does not run as root. Kallisti starts with a persistent self-signed Mumble certificate until the public certificate is available. Kallisti's `/data` claim holds SQLite, uploads, local backups and identity. Its HTTP readiness and liveness checks do not prove public ACME issuance or native Mumble reachability: verify both from outside the cluster.

The app's web port (8080) listens only on `127.0.0.1` in the pod, so other pods cannot reach it past Caddy. Kallisti 0.16.0 and older, including the chart's default images, do not know this setting and need a [NetworkPolicy](../../deploy/kubernetes/README.md#cluster-requirements) instead.

The app and copier run with no capabilities. Caddy receives only `NET_BIND_SERVICE` to bind 80/443. Each has a read-only root filesystem. The Pod's `fsGroup` and UID are 1000. Confirm your storage driver applies writable group ownership to both claims before installing. The Service preserves client IP with `externalTrafficPolicy: Local`; the load balancer must route only to the ready node. No horizontal scaling is supported: a second independent app replica would race on SQLite and duplicate Mumble listeners.

## Release checks

Uploads can optionally use a separate PVC mounted at `/data/uploads`; see the [commented chart examples and migration steps](../../deploy/kubernetes/README.md#optional-separate-uploads-pvc). With this customization, check permissions and backups for all three claims, and verify uploads on the uploads claim instead of the app claim. The default storage layout remains unchanged.

After configuring real images, capacities, resources, the app's Secret, any namespace-local image-pull Secrets for private registries, and a tested off-cluster backup, run `helm lint` and `helm template` as shown in the chart README. Check your provider supports mixed-protocol LoadBalancer Services on one IP, and confirm DNS resolves to the allocated IP. Once an operator explicitly installs the chart, check:

```sh
kubectl -n <namespace> get deployment,service,pvc,pods
kubectl -n <namespace> rollout status deployment/kallisti
kubectl -n <namespace> logs deployment/kallisti -c cert-sync --tail=100
kubectl -n <namespace> logs deployment/kallisti -c caddy --tail=100
```

Also open `https://<your-domain>` in a browser, verify a trusted certificate and WebSocket chat, and connect a native Mumble client on TCP/UDP 64738. From another pod, `http://<pod IP>:8080/healthz` must not answer. Confirm database backups and uploads are present in the app claim, and verify the off-cluster copy and restore procedure. Keep the secret outside Git; no plaintext Secret resource is in the chart. `helm.sh/resource-policy: keep` protects both PVCs on uninstall, but check your storage provider's reclaim policy too.

## Updates and rollback

Publish both immutable images, inspect the rendered chart diff, take and export a pre-update database backup, then upgrade. The app makes one-way database migrations at start. A Helm rollback only changes Kubernetes objects: an older binary may fail against the migrated database. To return to an older version, stop the Deployment, restore the database snapshot from before the upgrade (including SQLite WAL/SHM cleanup), then install the matching older images. Restore uploads and Mumble identity from the same recovery point if required. Caddy's claim holds its ACME account and certificates; retain it or expect reissuance. Do not delete or reformat PVCs as part of an ordinary rollback. See [Backups](../backups.md) for the database restore contract.

## Moving your data

Removing the chart from this repository does not touch a running release, but the release gets no more updates from here, security fixes included. To move to another installation, first note which Kallisti image runs now. Then scale the Deployment to zero and wait until its Pod is gone: until then Kallisti may still write to the database. Take along:

- The whole app claim (`/data`), hidden files and links included: the database, `uploads`, the backups and the server certificate. If `kallisti.db-wal` is there, it belongs to `kallisti.db` and can hold the newest messages: copy both.
- The [separate uploads claim](../../deploy/kubernetes/README.md#optional-separate-uploads-pvc), if the Deployment mounts one at `/data/uploads`. Its contents then become `uploads` in the new data folder; leave out the app claim's own `uploads`, which is out of date.
- Your settings and the SuperUser password from the Secret. The new installation does not read the chart's values. If you set `experimentalPrivateRoomMedia` or `privateRoomMediaNoSignedLinks`, set [their environment variables](../configuration.md#private-room-media-experiment) before the first start: without them, anyone with a link can load the files of private rooms.
- The Caddy claim, only to keep its ACME account and certificates. Otherwise the new Caddy requests new ones.

Copy into an empty data folder while the new installation is stopped. The files must belong to the user it runs as: see [Data](../install-docker.md#data) for Compose and [Backups](../backups.md#what-to-keep) for the binary. Start it with the version you noted or a newer one, never an older one, because database changes are one-way.

Keep the claims and an off-cluster copy until logins, the newest messages and both old and recent uploads work there. Check in a private browser window: a browser that was used before can show uploads from its cache. `helm uninstall` leaves the claims in place, but deleting them or their namespace can delete the data.
