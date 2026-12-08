<img src="./assets/brand/dockyard-app-icon.svg" alt="" width="64" height="64">

# Dockyard — Self-hosted Docker Registry

[![CI](https://github.com/KGMA74/dockyard/actions/workflows/ci.yml/badge.svg)](https://github.com/KGMA74/dockyard/actions/workflows/ci.yml)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](./LICENSE)
[![Artifact Hub](https://img.shields.io/endpoint?url=https://artifacthub.io/badge/repository/dockyard)](https://artifacthub.io/packages/search?repo=dockyard)

**[🇫🇷 Version française](./README.fr.md)**

A lightweight, self-hosted Docker Registry V2 server written in Go. Ships as a **single binary** with an embedded React UI — no external dependencies for local mode.

> Built on the [Docker Registry HTTP API V2](https://distribution.github.io/distribution/spec/api/) specification — the same protocol implemented by [distribution/distribution](https://github.com/distribution/distribution).

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="./assets/screenshots/overview-en-dark.png">
  <img src="./assets/screenshots/overview-en-light.png" alt="Dockyard console overview: repository, tag, storage and blob counts, recently pushed repositories, registry status, ready-to-copy docker login/tag/push commands and recent activity">
</picture>

## Features

- **Embedded UI** — React + Tailwind (shadcn/ui) console with shareable URLs for every page, repository and tag, a `Ctrl+K` command palette, role-aware navigation (readers only see what they can use), ready-to-copy `docker login/push/pull` commands (and podman / Kubernetes pull snippets), a getting-started checklist for new installs, a registry-wide vulnerabilities page, scans and reports one click from each tag, dark/light/system theme and EN/FR localization (a test keeps both languages in sync)
- **Two storage backends** — local filesystem or any S3-compatible object store (RustFS, MinIO, AWS S3, …)
- **Two modes** — embedded registry, or proxy/mirror in front of an existing registry
- **Multi-arch aware** — manifest lists (OCI indexes) resolve per-platform, real total size instead of 0
- **Vulnerability scanning and policy** — Trivy scans on demand or on every push, with reports to download as PDF, CSV or JSON; optionally refuse `docker pull` of images with vulnerabilities at or above a severity, with an expiring CVE allowlist for accepted risks. The vulnerability DB ships in the image, so scans work offline / air-gapped; the Java DB (images with jars) is downloaded at startup, or shipped too with `--build-arg TRIVY_JAVA_DB=true`
- **Robot accounts** — registry-only credentials for CI and clusters (`docker login -u robot+<name>`), pusher or reader, scoped to repository patterns, expiring, revocable at once
- **Signed-push enforcement** — reject pushes without a valid cosign signature, verified server-side
- **Garbage collection, retention policies, replication, byte quotas** — all with dry-run previews; GC runs on both the local and S3 backends
- **Tag diff, layer browser, server-side search** — inspect and compare images from the UI
- **In-app notifications, audit log, webhooks** — over the same event feed
- **Single sign-on** — any OpenID Connect provider (Authentik, Keycloak, Authelia, Entra ID…), set up from the console with a connection test (or from Helm values, then read-only), roles from groups, accounts created on first sign-in, profile pictures from the provider (optional); CLI secrets for docker login
- **JWT auth** on the admin API, Docker token auth on `/v2/*`, structured JSON logs, optional OpenTelemetry tracing

## Modes

| Mode | Description |
|---|---|
| `embedded` | Dockyard **is** the registry — stores blobs and manifests itself |
| `proxy` | Dockyard sits in front of an existing registry and exposes the admin UI/API |
| `mirror` | Pull-through cache: serves from local storage, fetches misses from `REGISTRY_URL` (write-through), also accepts direct pushes |

## Architecture

```mermaid
flowchart TB
    docker(["docker · CI · Kubernetes"])
    browser(["Browser"])

    subgraph dockyard["Dockyard"]
        v2["/v2 — Registry API<br/>token auth · RBAC · pull gate · cosign"]
        console["Web console + /api/admin<br/>JWT sessions · SSO · live updates"]
        engine["Registry engine<br/>embedded · proxy · mirror"]
        db[("SQLite<br/>users · scans · policies · audit")]
        hub(["Event hub"])
        scan["Scan dispatcher<br/>trivy subprocess"]
        jobs["GC · retention · replication<br/>quotas · webhooks"]
    end

    upstream["Upstream registry<br/>proxy / mirror modes"]
    storage[("Blob storage<br/>local disk or S3")]
    oidc["OIDC provider"]
    ghcr["ghcr.io<br/>trivy databases"]
    remote["Other registries<br/>webhook endpoints"]

    docker --> v2
    browser --> console
    v2 --> engine
    console --> engine
    console --> db
    console -.-> oidc
    engine -.-> upstream
    engine --> storage
    storage ~~~ upstream
    engine --> hub
    hub --> scan
    hub --> jobs
    scan -->|"pulls with a per-scan token"| v2
    scan -.->|"DB refresh, no credentials"| ghcr
    jobs --> remote
```

- **One process.** The registry protocol, the console and its API, and the background jobs all run in the same Go binary. Blobs and manifests go to the storage backend; accounts, sessions, scan results, policies and the audit log go to an embedded SQLite database.
- **`/v2`** speaks the Docker Registry protocol to `docker`, CI runners and Kubernetes. Every request passes token auth (`/v2/token`), role and repository-pattern checks, then the vulnerability pull gate and the signed-push check, before reaching the registry engine. In `proxy` and `mirror` modes the engine forwards to the upstream registry.
- **Events** (push, delete, scan, GC…) drive the rest: scan on push, replication, webhooks, and the console's live notifications.
- **Scanning** runs Trivy as a subprocess. Trivy pulls the image back from Dockyard on `localhost` with a short-lived token for that repository alone. Its vulnerability databases are refreshed from ghcr.io without any credentials.

## Getting Started

**Prerequisites:** Go 1.26+, Node.js 22+ (to build the UI), Docker.

```bash
cp .env.example .env   # adjust values as needed

# Terminal 1 — Go server
make run

# Terminal 2 — Vite dev server with hot reload (proxies /api → Go)
make ui-dev
```

Open `http://localhost:5173` for the UI with hot reload, or `http://localhost:<PORT>` to use the embedded UI.

**Production binary:** `make release` (builds the UI, then embeds it in `dockyard.exe`). See [Makefile targets](./API.md#makefile) for the individual steps.

**Docker:**

```bash
docker pull ghcr.io/kgma74/dockyard:latest
docker run -p 8080:8080 --env-file .env ghcr.io/kgma74/dockyard:latest
```

**Helm:**

```bash
helm upgrade --install dockyard oci://ghcr.io/kgma74/charts/dockyard \
  --namespace registry --create-namespace \
  --set auth.password=changeme
```

See `helm/dockyard/values.yaml` for the full set of options. A Terraform module (`terraform/`) provisions an S3 bucket + scoped IAM user and deploys the chart in one `terraform apply` — see `terraform/README.md`.

## Configuration

```env
PORT=8080
REGISTRY_MODE=embedded          # embedded | proxy | mirror

REGISTRY_STORAGE_BACKEND=local  # local | s3
REGISTRY_STORAGE_PATH=./data/registry

# S3 / MinIO / RustFS (when REGISTRY_STORAGE_BACKEND=s3)
S3_ENDPOINT=http://rustfs:9000
S3_ACCESS_KEY=your-access-key
S3_SECRET_KEY=your-secret-key
S3_BUCKET=dockyard-registry
S3_REGION=us-east-1
S3_SECURE=false

AUTH_USERNAME=admin
AUTH_PASSWORD=changeme123       # initial password (first startup only)
JWT_SECRET=change-this-to-a-long-random-secret

# Auth on /v2/* — Docker token auth + Basic fallback. On by default; false = open registry (dev only).
V2_AUTH_ENABLED=true
```

The bucket for the S3 backend is created automatically on first startup if it doesn't exist. Garbage collection works on both backends (the S3 credentials need `s3:ListBucket`); only the storage-tree debug view is local-backend only.

Single sign-on, public-read (anonymous pull), rate limiting, trusted proxies, CORS, native TLS, Prometheus/OpenTelemetry, Trivy scanning, cosign enforcement, and proxy/mirror upstream credentials are all documented in the **[full configuration reference](./CONFIGURATION.md)**.

## Authentication

Accounts live in SQLite with three roles — **admin**, **pusher**, **reader** — and optional `repo_patterns` globs restricting a user to matching repositories. `/api/admin/*` uses short-lived JWTs (15 min, refreshed via a rotating 30-day refresh token); `/v2/*` uses Docker's own token dance (`docker login` against `/v2/token`, Basic auth as a fallback) and honors the same roles.

```bash
docker login localhost:8080 -u admin -p changeme123
docker push localhost:8080/myimage:latest
```

> **Docker Desktop on Windows/Mac:** use `host.docker.internal` instead of `localhost`, and add it to `insecure-registries` in `Settings → Docker Engine`.

Full login/refresh/password-change examples and the complete admin + registry API reference are in **[API.md](./API.md)**.

## License

MIT — see [LICENSE](./LICENSE).
