# Configuration

Dockyard reads environment variables, or a `.env` file next to the binary. With Helm, the [chart's values](./helm/dockyard/README.md) set them for you. The console shows the values in effect under *Settings → Server configuration*, secrets left out.

Start with [the essentials](#essentials). Everything else has a working default.

- [Essentials](#essentials)
- [Storage](#storage)
- [Registry access](#registry-access)
- [Libraries (Maven, npm)](#libraries-maven-npm)
- [Single sign-on](#single-sign-on)
- [HTTPS](#https)
- [Network protection](#network-protection)
- [Vulnerability scanning](#vulnerability-scanning)
- [Signed pushes](#signed-pushes)
- [Nightly maintenance](#nightly-maintenance)
- [Proxy and mirror modes](#proxy-and-mirror-modes)
- [Observability](#observability)

Durations are written `30s`, `5m`, `720h`.

## Essentials

| Variable | Default | |
|---|---|---|
| `AUTH_USERNAME` | *required* | First administrator |
| `AUTH_PASSWORD` | *required* | Their password, used on the first start only |
| `JWT_SECRET` | *required* | Signs sessions: a long random string (`openssl rand -hex 32`) |
| `JWT_SECRET_PREVIOUS` | | The old secret, while [rotating](#rotating-jwt_secret) |
| `PORT` | `8080` | |
| `REGISTRY_MODE` | `embedded` | `embedded`, `proxy` or `mirror`, see [below](#proxy-and-mirror-modes) |

### Rotating `JWT_SECRET`

Put the new value in `JWT_SECRET` and the old one in `JWT_SECRET_PREVIOUS`: nobody is signed out. Remove the old one after a few days. An SSO client secret saved from the console is encrypted with a key derived from `JWT_SECRET`.

## Storage

| Variable | Default | |
|---|---|---|
| `REGISTRY_STORAGE_BACKEND` | `local` | `local` or `s3` |
| `REGISTRY_STORAGE_PATH` | `./data/registry` | Data directory. Keep it on a persistent volume **with S3 too**: it holds the database |
| `S3_ENDPOINT` | | `host:port`, **without** `http://` |
| `S3_SECURE` | `false` | `true` to reach the endpoint over HTTPS |
| `S3_BUCKET` | `dockyard-registry` | Created at startup if missing |
| `S3_REGION` | `us-east-1` | |
| `S3_ACCESS_KEY`, `S3_SECRET_KEY` | | They need `s3:ListBucket`, or garbage collection cannot run |

## Registry access

| Variable | Default | |
|---|---|---|
| `V2_AUTH_ENABLED` | `true` | `false` opens image push and pull to everyone: development only |
| `V2_ANONYMOUS_PULL` | `false` | `true` lets anyone pull images; pushing still needs an account |

Neither applies to libraries, which always need an account.

## Libraries (Maven, npm)

Embedded mode only. The [libraries guide](./LIBRARIES.md) covers publishing and installing.

| Variable | Default | |
|---|---|---|
| `PACKAGES_ENABLED` | `false` | Serves `/maven`, `/npm`, `/pypi`, `/cargo`, `/composer` and `/go` |
| `PACKAGES_PUBLIC_URL` | *required when enabled* | Address build tools use, with no path: `https://registry.example.com` |
| `PACKAGES_MAX_UPLOAD_MB` | `100` | Largest file. An npm publication is held in memory whole |
| `PACKAGES_MAVEN_UPSTREAM` | | Public Maven registry to cache at `/cache/maven`, e.g. `https://repo.maven.apache.org/maven2` |
| `PACKAGES_NPM_UPSTREAM` | | Public npm registry to cache at `/cache/npm`, e.g. `https://registry.npmjs.org` |
| `PACKAGES_PYPI_UPSTREAM` | | Public Python index to cache at `/cache/pypi`: `https://pypi.org`, or a mirror that serves the JSON pages of PEP 691 |
| `PACKAGES_CACHE_MAX_MB` | `5120` | Size of that cache on the volume; the files unused for longest go first |

> Before enabling: image names starting with `pkg/` become reserved. Dockyard logs a warning for each existing image this makes unreachable.

## Single sign-on

Any OpenID Connect provider works: Thil Gate, Keycloak, Authentik, Authelia, Zitadel, Entra ID, Google, Dex… Register Dockyard there as a confidential client, with the redirect URI `https://<host>/api/admin/auth/oidc/callback`.

Configure it in one of two places:

- **In the console**, under *Settings → Single sign-on*: applied at once, with a connection test. Leave the variables below unset, except `OIDC_CLIENT_SECRET` if you prefer to keep the secret in your deployment.
- **In the environment**: setting `OIDC_ISSUER_URL` turns SSO on, and the console then shows the configuration read-only.

| Variable | Default | |
|---|---|---|
| `OIDC_ISSUER_URL` | | e.g. `https://auth.example.com/application/o/dockyard/` |
| `OIDC_CLIENT_ID`, `OIDC_CLIENT_SECRET` | | |
| `OIDC_REDIRECT_URL` | the host the browser used | Set it when a proxy rewrites the host |
| `OIDC_DISPLAY_NAME` | `SSO` | The button reads "Sign in with …" |
| `OIDC_SCOPES` | `openid,profile,email,groups` | |
| `OIDC_USERNAME_CLAIM` | `preferred_username` | Falls back to the e-mail address |
| `OIDC_GROUPS_CLAIM` | `groups` | Read from the ID token, else from UserInfo |
| `OIDC_PICTURE_CLAIM` | `picture` | An `https` picture URL; `none` keeps initials |
| `OIDC_ADMIN_GROUPS`, `OIDC_PUSHER_GROUPS`, `OIDC_READER_GROUPS` | | Comma-separated. When any is set, roles follow the groups at every sign-in; otherwise administrators manage them |
| `OIDC_DEFAULT_ROLE` | `reader` | For people in none of the groups: `reader`, `pusher`, `admin`, or `none` to refuse them |

Accounts are created at the first sign-in. They are matched on the provider's subject, never on the username, so an SSO identity cannot take over a local account. They have no password: for `docker login`, create a CLI secret in *Settings*. `dockyard-cli login` needs none, it signs in through the browser.

## HTTPS

Leave it off behind a reverse proxy or an ingress that terminates TLS.

| Variable | Default | |
|---|---|---|
| `TLS_MODE` | `off` | `static` (your certificate), `self-signed`, or `acme` (Let's Encrypt) |
| `TLS_CERT_FILE`, `TLS_KEY_FILE` | | For `static` |
| `TLS_DOMAIN` | | For `acme`, which also needs port 443 reachable from the internet |
| `TLS_ACME_EMAIL` | | |

With `self-signed`, Docker hosts must trust `<data directory>/tls/cert.pem` or list the registry in `insecure-registries`.

## Network protection

| Variable | Default | |
|---|---|---|
| `RATE_LIMIT_LOGIN_PER_MIN` | `10` | Sign-in attempts per address; `0` disables |
| `RATE_LIMIT_GLOBAL_RPS` | `100` | Requests per second and per address on everything; `0` disables |
| `TRUSTED_PROXIES` | loopback and private networks | CIDR ranges whose `X-Forwarded-For` is believed. Never list a public range you do not control: clients choose what this header says |
| `CORS_ALLOWED_ORIGINS` | none | Other web origins allowed to call the API |

## Vulnerability scanning

`SCAN_ENABLED=true` is enough. Scan on push, pull blocking and accepted CVEs are then set in the console, under *Security*.

| Variable | Default | |
|---|---|---|
| `SCAN_ENABLED` | `false` | |
| `SCAN_RETENTION` | `720h` | How long replaced and failed scans are kept. The latest scan of a stored image never expires |
| `SCAN_TIMEOUT` | `5m` | Per scan |
| `SCAN_DEDUP_WINDOW` | `1h` | A scan of the same image within this time is reused |
| `SCAN_MAX_REPORT_BYTES` | `20971520` | 20 MiB |
| `TRIVY_OFFLINE` | `false` | `true` never downloads the databases, for isolated networks |
| `TRIVY_SERVER_URL` | | Use a shared `trivy server` instead of the bundled Trivy's own database |
| `TRIVY_CACHE_DIR` | `<data directory>/trivy-cache` | |
| `TRIVY_INSECURE_REGISTRY` | `true` | Trivy pulls from Dockyard on `localhost`, in plain HTTP unless `TLS_MODE` is set |
| `TRIVY_BIN_PATH`, `TRIVY_DB_SEED_DIR` | `/trivy`, `/opt/trivy-cache` | Paths inside the image |

**Databases.** The image ships a vulnerability database, so the first scan works without internet access. Dockyard refreshes it at startup and every 12 hours, along with the Java database (images with jars), which is about 1 GB to download and larger once unpacked: size the volume for it. For isolated networks, build the image with `--build-arg TRIVY_JAVA_DB=true` to ship the Java database too.

**Credentials.** Trivy pulls each image with a token limited to that repository, valid for the scan plus a minute. It never sees Dockyard's own secrets: its environment holds only `PATH`, the proxy variables and the CA settings.

## Signed pushes

| Variable | Default | |
|---|---|---|
| `REQUIRE_SIGNED_PUSH` | `false` | Refuse a tag whose image has no valid cosign signature |
| `COSIGN_PUBLIC_KEYS_DIR` | | Directory of `*.pem` public keys |

Push by digest, run `cosign sign`, then push the tag. Exceptions per repository are set in the console, under *Security*. Keyless (Fulcio, Rekor) verification is not supported, and libraries are not concerned.

## Immutable tags

In the console, under *Security → Immutable tags*, protect the tags that must never change, such as `v*` in every repository. A push that would move one is refused with `409`; pushing the same image again passes, so a failed job can be retried. An administrator can still delete a protected tag, and so can a retention rule. In mirror mode, tags copied from the upstream follow the upstream.

## Nightly maintenance

Every day at 00:00 UTC, in this order:

1. the database is backed up, if [backups](#backups) are on;
2. retention rules delete old tags (images only);
3. garbage collection deletes the files nothing references;
4. uploads abandoned for 24 hours are removed;
5. scans of deleted images go, then replaced and failed scans older than `SCAN_RETENTION`;
6. webhook and replication deliveries finished for 30 days go;
7. Trivy's cache of analysed layers is dropped if it exceeds 512 MB.

| Variable | Default | |
|---|---|---|
| `GC_GRACE_PERIOD` | `1h` | Files written more recently are left alone: they may belong to a push in progress |

The audit log is never cleaned.

## Backups

Accounts, robots, policies, scans and the audit log live in one SQLite file on the volume. With backups on, a checked and compressed copy goes to an S3 bucket every night. **Images and libraries are not in it**: with local storage, copy the volume; with S3 storage, use your provider's versioning or replication.

| Variable | Default | |
|---|---|---|
| `BACKUP_ENABLED` | `false` | Turns backups on |
| `BACKUP_KEEP` | `30` | Newest backups kept |
| `BACKUP_S3_ENDPOINT`, `_BUCKET`, `_REGION`, `_SECURE`, `_ACCESS_KEY`, `_SECRET_KEY` | the `S3_*` values | Where they go. A bucket on another server survives the loss of this one |
| `BACKUP_S3_PREFIX` | `backups` | Folder in the bucket |
| `BACKUP_RESTORE_ON_EMPTY` | `false` | When the volume holds no database, start from the latest backup |

The bucket must exist. Backups contain password hashes and webhook secrets: keep it private. Restoring also takes the same `JWT_SECRET`, or the SSO client secret must be entered again.

To restore by hand, stop the server, then:

```bash
docker run --rm -v dockyard-data:/data --env-file .env ghcr.io/kgma74/dockyard:latest \
  restore-backup            # the latest, or: restore-backup dockyard-20261224T000000Z.db.gz
```

The replaced database stays next to the new one, as `dockyard.db.before-restore-…`. If libraries were published since the backup, run `dockyard-cli libraries reindex` afterwards.

## Proxy and mirror modes

`proxy` puts Dockyard's console and accounts in front of another registry. `mirror` also keeps a copy of what is pulled, and accepts pushes.

| Variable | Default | |
|---|---|---|
| `REGISTRY_URL` | *required* | The other registry, e.g. `https://registry-1.docker.io` |
| `REGISTRY_USERNAME`, `REGISTRY_PASSWORD` | | Its credentials |
| `MIRROR_TAG_TTL` | `5m` | How long a tag is trusted before asking the other registry again |

With `REGISTRY_URL=https://registry-1.docker.io` in mirror mode, `docker pull <host>/library/alpine:latest` caches from Docker Hub.

## Observability

| Variable | Default | |
|---|---|---|
| `METRICS_ENABLED` | `true` | Prometheus metrics on `/metrics`, without authentication: keep the port private or turn it off |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | | Sends OpenTelemetry traces over OTLP/HTTP, e.g. `http://otel-collector:4318` |
