# Dockyard

A self-hosted artifact registry for Docker images and Maven, npm, PyPI, Cargo, Composer and Go libraries, with an embedded UI, S3-compatible storage, vulnerability scanning, and optional proxy or pull-through mirror modes in front of an existing registry.

## TL;DR

```bash
helm upgrade --install dockyard oci://ghcr.io/kgma74/charts/dockyard \
  --namespace registry --create-namespace \
  --set auth.password=changeme
```

## Introduction

This chart deploys Dockyard, either as:

- **`embedded`** — Dockyard is the registry itself, storing blobs/manifests on a local PVC or an S3-compatible bucket.
- **`proxy`** — Dockyard forwards `/v2/*` traffic to an existing upstream registry and exposes the same admin API/UI in front of it.
- **`mirror`** — a pull-through cache: Dockyard serves from its own storage, fetches what it lacks from the upstream registry (`registry.proxy.*`) and keeps it, and accepts direct pushes too.

## Prerequisites

- Kubernetes 1.23+
- Helm 3.8+ (for OCI registry support)
- A `storageClass` available in the cluster if using the local storage backend

## Installing the Chart

```bash
helm upgrade --install dockyard oci://ghcr.io/kgma74/charts/dockyard \
  --namespace registry --create-namespace \
  --set auth.password=changeme
```

The JWT secret used to sign admin sessions is auto-generated on first install and preserved across upgrades — set `auth.jwtSecret` explicitly only if you need to pin it (e.g. to share it across releases).

## Uninstalling the Chart

```bash
helm uninstall dockyard --namespace registry
```

This does not delete the PVC created for local storage; remove it manually if you no longer need the data.

## Parameters

### Image

| Name                  | Description                                   | Value                       |
| ---------------------- | ---------------------------------------------- | ---------------------------- |
| `image.repository`      | Image repository                                | `ghcr.io/kgma74/dockyard`    |
| `image.pullPolicy`      | Image pull policy                               | `Always`                     |
| `image.tag`             | Image tag (defaults to the chart's appVersion) | `""`                          |
| `imagePullSecrets`      | Image pull secrets                              | `[]`                          |

### Registry

| Name                        | Description                                             | Value        |
| ----------------------------- | ---------------------------------------------------------- | -------------- |
| `registry.mode`                | `embedded`, `proxy` or `mirror`                             | `embedded`    |
| `registry.storage.backend`     | `local` or `s3` (embedded and mirror modes)                 | `local`       |
| `registry.storage.path`        | Filesystem path for local storage                           | `/data/registry` |
| `registry.s3.endpoint`         | S3 endpoint as `host:port`, without `http://`, e.g. `s3.eu-west-1.amazonaws.com` | `""` |
| `registry.s3.bucket`           | Bucket name (created automatically if missing)              | `dockyard-registry` |
| `registry.s3.region`           | Bucket region                                               | `us-east-1`    |
| `registry.s3.secure`           | Use TLS for the S3 endpoint                                 | `"true"`       |
| `registry.s3.accessKey`        | S3 access key                                                | `""`           |
| `registry.s3.secretKey`        | S3 secret key                                                | `""`           |
| `registry.proxy.url`           | Upstream registry URL (proxy and mirror modes)              | `""`           |
| `registry.proxy.username`      | Upstream registry username                                  | `""`           |
| `registry.proxy.password`      | Upstream registry password                                  | `""`           |

### Auth

| Name                    | Description                                                              | Value        |
| ------------------------- | --------------------------------------------------------------------------- | -------------- |
| `auth.username`            | Admin UI/API username                                                       | `admin`       |
| `auth.password`            | Admin UI/API password (only used on first install)                          | `changeme`    |
| `auth.v2Enabled`           | Require auth (Docker token auth + Basic fallback) on `/v2/*` (Docker push/pull) | `true`     |
| `auth.v2AnonymousPull`     | Allow unauthenticated pulls while pushes still require login (public-read registry). Only relevant when `v2Enabled` is true | `false` |
| `auth.jwtSecret`           | JWT signing secret — auto-generated on first install if left empty          | `""`           |
| `auth.existingSecret`      | Name of an existing Secret holding `jwt-secret`/`auth-password` (and optionally S3 keys, `OIDC_CLIENT_SECRET`) | `""`           |
| `oidc.enabled`             | Single sign-on configured from these values, read-only in the console (redirect URI: `https://<host>/api/admin/auth/oidc/callback`). Leave `false` to set SSO up in the console instead (Settings → Single sign-on), optionally with `oidc.clientSecret` kept here | `false` |
| `oidc.issuerURL` / `oidc.clientID` / `oidc.clientSecret` | Provider issuer and confidential client credentials | `""` |
| `oidc.displayName`         | Label of the "Sign in with …" button                                         | `SSO`          |
| `oidc.adminGroups` / `pusherGroups` / `readerGroups` | Groups mapped to roles; when set, roles are synced at every sign-in | `[]` |
| `oidc.defaultRole`         | Role for users in none of the groups (`reader`, `pusher`, `admin`, or `none` to refuse them) | `reader` |
| `oidc.usernameClaim` / `oidc.groupsClaim` | Claims read for the username and the groups                        | `preferred_username` / `groups` |

### Libraries (Maven, npm, PyPI, Cargo, Composer, Go)

Private repositories on `/maven`, `/npm`, `/pypi`, `/cargo`, `/composer` and `/go`, next to the images: see the [guide](https://github.com/KGMA74/dockyard/blob/main/LIBRARIES.md). `registry.mode` must be `embedded`. Image names starting with `pkg/` become reserved.

| Name                      | Description                                                                     | Value   |
| ---------------------------- | ------------------------------------------------------------------------------- | --------- |
| `libraries.enabled`           | Serve the libraries                                                              | `false`  |
| `libraries.publicURL`         | Address build tools use, with no path. Empty = `https://<first ingress host>`    | `""`     |
| `libraries.maxUploadMB`       | Largest file. An npm publication is held in memory whole                         | `100`    |
| `libraries.cache.maven`, `.npm`, `.pypi` | Public registries to cache at `/cache/maven`, `/cache/npm` and `/cache/pypi` | `""`     |
| `libraries.cache.maxMB`       | Size of that cache on the volume                                                  | `5120`   |

### Signed push (cosign)

| Name                        | Description                                                                          | Value  |
| ----------------------------- | ----------------------------------------------------------------------------------------- | -------- |
| `signing.enabled`              | Reject tag pushes without a valid cosign signature, verified against configured public keys. Signing itself always happens client-side (cosign CLI) — Dockyard never holds private keys, and does not support keyless (Fulcio/Rekor) verification | `false` |
| `signing.publicKeysSecret`     | Name of an existing Secret whose keys (one or more `*.pem` files) get mounted read-only and scanned for public keys to verify against | `""` |

### Vulnerability scanning (Trivy)

Scans never download a database themselves: Dockyard refreshes the vulnerability DB and the Java DB (needed for images with jars) at startup and every 12 hours, without credentials, unless `scan.offline` is set. Scans queued during the first download wait for it. With registry auth on, each scan pulls with a short-lived token for that repository alone; there is nothing to configure.

| Name                        | Description                                                                          | Value      |
| ----------------------------- | ----------------------------------------------------------------------------------------- | ------------ |
| `scan.enabled`                 | Enable Trivy scans: on demand, on push (vulnerability policy) and downloadable reports (PDF, CSV, JSON) | `false`     |
| `scan.trivyServerURL`          | External `trivy server --listen` to defer to (shared DB across instances). Empty = standalone: the vulnerability DB shipped in the image seeds `cacheDir` on startup, so the first scan needs no internet access | `""` |
| `scan.offline`                 | Air-gapped mode: never download the DBs, scan with those shipped in the image (or already cached). The default image ships no Java DB: build one with `--build-arg TRIVY_JAVA_DB=true` to scan Java images offline | `false` |
| `scan.cacheDir`                | Trivy vulnerability DB cache path. Empty = computed automatically under `<registry.storage.path>/trivy-cache` | `""` |
| `scan.timeout`                 | Per-scan timeout                                                                           | `5m`        |
| `scan.maxReportBytes`          | Max stored report size                                                                     | `20971520`  |
| `scan.dedupWindow`             | Re-use a recent scan result for the same digest instead of re-scanning                     | `1h`        |
| `scan.retention`               | How long replaced and failed scans are kept. The latest scan of a stored image never expires | `720h`     |
| `scan.insecureRegistry`        | Trivy pulls the scanned image from Dockyard's own `/v2` on localhost — plain HTTP unless `tls.mode` is set | `true` |

### TLS

| Name                      | Description                                                                         | Value    |
| ---------------------------- | ------------------------------------------------------------------------------------- | ---------- |
| `tls.mode`                    | `off` \| `static` \| `self-signed` \| `acme` — served natively by Dockyard             | `off`     |
| `tls.domain`                  | Domain name (required for `acme`)                                                     | `""`       |
| `tls.acmeEmail`                | ACME account email (`acme` mode only)                                                 | `""`       |
| `tls.existingCertSecret`       | `kubernetes.io/tls` Secret (`tls.crt`/`tls.key`) mounted read-only (`static` mode)     | `""`       |

### Replicas and availability

Dockyard runs as **a single replica**. Users, sessions, retention/replication policies and the audit log live in SQLite on the pod's volume; a second replica would serve its own divergent copy (a user created on one pod unknown to the other, sessions rejected at random). The chart refuses to render with `replicaCount > 1` or `autoscaling.enabled: true`, and uses the `Recreate` update strategy whenever a volume is mounted, since a ReadWriteOnce volume cannot be attached to the old and new pod at once.

| Name                                     | Description                                                                                     | Value  |
| ------------------------------------------- | --------------------------------------------------------------------------------------------------- | -------- |
| `podDisruptionBudget.enabled`                | Protect against voluntary disruptions (node drains, cluster upgrades) evicting too many replicas at once | `false` |
| `podDisruptionBudget.minAvailable`           | Minimum available replicas (takes precedence over `maxUnavailable` if both are set)                 | `1`     |
| `podDisruptionBudget.maxUnavailable`         | Maximum unavailable replicas                                                                        | `""`    |
| `probes.liveness.*` / `probes.readiness.*`   | `initialDelaySeconds`/`periodSeconds`/`timeoutSeconds`/`failureThreshold` — tune for slower storage backends (S3) or resource-constrained nodes | see values.yaml |

### Metrics

| Name                             | Description                                                                 | Value   |
| ----------------------------------- | -------------------------------------------------------------------------------- | --------- |
| `metrics.serviceMonitor.enabled`     | Create a Prometheus Operator `ServiceMonitor` (requires the CRDs, e.g. `kube-prometheus-stack`). Dockyard itself serves `/metrics` whenever `METRICS_ENABLED=true` | `false` |
| `metrics.serviceMonitor.interval`    | Scrape interval                                                                   | `30s`    |
| `metrics.serviceMonitor.labels`      | Extra labels for Prometheus instance selection (e.g. `release: kps`)              | `{}`     |

### Ingress

| Name                       | Description                                                                                   | Value    |
| ---------------------------- | -------------------------------------------------------------------------------------------------- | ---------- |
| `ingress.enabled`             | Enable ingress                                                                                       | `false`   |
| `ingress.className`           | `traefik` (streams large blob uploads out of the box) or `nginx`                              | `""`       |
| `ingress.annotations`         | Extra ingress annotations. For `nginx`, set `proxy-body-size: "0"` and `proxy-request-buffering: "off"` to allow large blob uploads | `{}`       |
| `ingress.certManager.clusterIssuer` | Cluster-issuer name (e.g. `letsencrypt-prod`) — adds the `cert-manager.io/cluster-issuer` annotation automatically; requires cert-manager already installed. Leave empty to manage TLS yourself, or use `tls.mode: acme` instead (no ingress controller or cert-manager needed) | `""` |
| `ingress.hosts`               | Ingress hosts/paths                                                                                   | see values.yaml |
| `ingress.tls`                 | Ingress TLS configuration                                                                             | `[]`       |

### Persistence

The volume is mounted at `registry.storage.path` **with both storage backends**. With `local` it holds the images and Dockyard's state; with `s3` the images go to the bucket and the volume only holds the state — users, sessions, policies and audit log (SQLite), the Trivy cache and ACME certificates. 1–2Gi is enough without scanning; with `scan.enabled`, keep a few Gi for the Trivy databases (the Java DB alone is ~1 GB to download and larger unpacked) — the default 10Gi covers it. With `persistence.enabled: false` all of that is lost on every pod restart.

| Name                          | Description                              | Value          |
| ------------------------------- | ------------------------------------------- | ---------------- |
| `persistence.enabled`             | Create a PVC mounted at `registry.storage.path` (both backends) | `true`         |
| `volumePermissions.enabled`       | Init container (root) that hands a volume written by 0.10.x or earlier to the non-root account; does nothing once done. Turn it off under the `restricted` Pod Security Standard | `true` |
| `backup.enabled`                  | Copy the database to S3 every night | `false` |
| `backup.keep`, `backup.prefix`    | Backups kept, and folder in the bucket | `30`, `backups` |
| `backup.restoreOnEmpty`           | Start from the latest backup when the volume holds no database | `false` |
| `backup.s3.*`                     | Bucket of the backups; empty fields take the values of `registry.s3` | |
| `persistence.storageClass`        | StorageClass to use                         | `""`           |
| `persistence.accessMode`          | PVC access mode                             | `ReadWriteOnce`|
| `persistence.size`                | PVC size                                    | `10Gi`         |
| `persistence.existingClaim`       | Use an existing PVC instead of creating one | `""`           |

See [`values.yaml`](./values.yaml) for the complete list of configurable parameters, including `replicaCount`, `resources`, `podAnnotations`, `securityContext`, `nodeSelector`, `tolerations`, `affinity` and `serviceAccount.*`.

Byte quotas (per-repo/per-user) and push-based replication to other registries are configured at runtime through the admin API/UI (Settings), not through Helm values — there is nothing to set here for those.

## Large blob uploads behind an ingress

Pushing large images (many/large layers) through an ingress controller can fail with connection-reset errors unless request buffering is disabled. Traefik (`ingress.className: traefik`) streams both directions by default, so no extra configuration is needed — do not add a buffering `Middleware`, it fully buffers the request and response and breaks both large blob uploads and the SSE live-update feed. For `nginx`, add these annotations yourself:

```yaml
ingress:
  className: nginx
  annotations:
    nginx.ingress.kubernetes.io/proxy-body-size: "0"
    nginx.ingress.kubernetes.io/proxy-request-buffering: "off"
    nginx.ingress.kubernetes.io/proxy-read-timeout: "600"
    nginx.ingress.kubernetes.io/proxy-send-timeout: "600"
```

## License

MIT — see the [project LICENSE](https://github.com/kgma74/dockyard/blob/main/LICENSE).
