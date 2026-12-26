<img src="./assets/brand/dockyard-app-icon.svg" alt="" width="64" height="64">

# Dockyard

[![CI](https://github.com/KGMA74/dockyard/actions/workflows/ci.yml/badge.svg)](https://github.com/KGMA74/dockyard/actions/workflows/ci.yml)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](./LICENSE)
[![Artifact Hub](https://img.shields.io/endpoint?url=https://artifacthub.io/badge/repository/dockyard)](https://artifacthub.io/packages/search?repo=dockyard)

**[🇫🇷 Version française](./README.fr.md)**

**Dockyard is a self-hosted artifact registry.** It stores, secures and serves what your teams build: Docker images and Java, JavaScript, Python, PHP, Go and Rust libraries.

It covers the whole path of an artifact, from the CI job that publishes it to the server that pulls it: who may publish and read, and who is told. Vulnerability scans cover images and the dependencies of libraries. Images also get signature checks, retention and replication. One set of accounts, one storage, one console, in a single Go binary with no database to install.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="./assets/screenshots/overview-en-dark.png">
  <img src="./assets/screenshots/overview-en-light.png" alt="Dockyard console overview: repository, tag, storage and blob counts, images pushed recently, latest libraries, registry status">
</picture>

## What it does

| | |
|---|---|
| **Docker images** | The OCI registry API, checked by its official conformance suite: `docker push` and `pull` that resume when cut, multi-arch, tag comparison, layer browser, export and import |
| **Libraries** | Private Maven, npm, PyPI, Cargo, Composer and Go repositories for `gradle publish`, `mvn deploy`, `npm publish`, `twine upload`, `cargo publish` and `dockyard-cli`, with the same accounts and storage as the images, and a cache of Maven Central, npmjs and PyPI. [Guide](./LIBRARIES.md) |
| **Security** | Trivy scans of images and of libraries' dependencies, on demand or on push, reports in PDF, CSV or JSON, pulls blocked above a severity, cosign signatures required on push. The container never runs as root, and [releases are signed](./SECURITY.md) |
| **Access** | Three roles limited to repository patterns, robot accounts for CI and agents, with an expiring secret or none at all (GitHub Actions and Thil Gate tokens), single sign-on with Thil Gate or any OpenID Connect provider, audit log |
| **Upkeep** | Retention rules, garbage collection, quotas, immutable tags, database backups to S3, and nightly cleanup of outdated scans, each with a preview where something could be lost |
| **Integrations** | Webhooks (Slack, Discord, signed JSON), replication to other registries, Prometheus metrics, OpenTelemetry traces |
| **Console** | Live, in English and French, light or dark, with commands and files to copy that already hold your registry's address |

Files are stored on the local disk or in any S3-compatible bucket. Dockyard can also sit in front of an existing registry, as a `proxy` or a pull-through `mirror`.

### New: libraries, now with Python, Rust, PHP and Go

Dockyard now does for private libraries what people run Nexus for, without a second server. A published version never changes, reading always needs an account, and a [GitHub Action](./LIBRARIES.md#github-actions) publishes from any repository in one step.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="./assets/screenshots/libraries-en-dark.png">
  <img src="./assets/screenshots/libraries-en-light.png" alt="Libraries page: Maven and npm packages with their latest version, and a guide with the files to paste for Gradle, Maven, npm or GitHub Actions">
</picture>

## Architecture

![Dockyard architecture: Docker, Kubernetes, build tools, CI and people reach one port; the access layer checks every request; the registry engine serves images and libraries; files go to disk or S3, everything else to SQLite; events drive scans, webhooks, replicas and the console](./assets/architecture.svg)

- **One rule for every door.** The repository that is authorized is computed by the same code as the one that is served, for `/v2`, `/maven`, `/npm`, `/pypi`, `/cargo`, `/composer` and `/go` alike.
- **One storage format.** A library version is an OCI manifest, like an image. Deduplication, S3, quotas and garbage collection work on both.
- **One replica.** Accounts, scans, policies and the audit log live in SQLite on the volume, so Dockyard does not scale horizontally.

## Quick start

```bash
docker run -d --name dockyard -p 8080:8080 -v dockyard-data:/data \
  -e REGISTRY_STORAGE_PATH=/data \
  -e AUTH_USERNAME=admin -e AUTH_PASSWORD=changeme123 \
  -e JWT_SECRET="$(openssl rand -hex 32)" \
  ghcr.io/kgma74/dockyard:latest
```

Open `http://localhost:8080`, sign in and change the password. On Kubernetes:

```bash
helm upgrade --install dockyard oci://ghcr.io/kgma74/charts/dockyard \
  --namespace registry --create-namespace --set auth.password=changeme123
```

The [chart's README](./helm/dockyard/README.md) lists its values, and [`terraform/`](./terraform/README.md) creates an S3 bucket and deploys the chart in one go.

### Push and pull an image

```bash
docker login localhost:8080 -u admin
docker tag my-image:latest localhost:8080/my-team/my-image:1.0.0
docker push localhost:8080/my-team/my-image:1.0.0

docker pull localhost:8080/my-team/my-image:1.0.0
```

Docker Desktop on Windows and Mac: use `host.docker.internal:8080` instead of `localhost:8080`, and add it to `insecure-registries` in *Settings → Docker Engine*.

### Publish and install a library

Turn the feature on with `PACKAGES_ENABLED=true` and `PACKAGES_PUBLIC_URL=https://registry.example.com`, then point the build tool at the registry:

```bash
./gradlew publish      # or: mvn deploy, npm publish, twine upload, cargo publish
```

```kotlin
dependencies { implementation("com.example:my-library:1.0.0") }
```

The complete files for Gradle, Maven, npm, Python, Cargo, Composer, Go and GitHub Actions are in **[LIBRARIES.md](./LIBRARIES.md)**, and in the console with your own address filled in.

## Documentation

| | |
|---|---|
| [CONFIGURATION.md](./CONFIGURATION.md) | Every setting, by topic |
| [LIBRARIES.md](./LIBRARIES.md) | Publish and install Maven, npm, Python, Rust, PHP and Go libraries |
| [API.md](./API.md) | Admin API, registry API, `dockyard-cli`, Makefile |
| [`api/openapi.yaml`](./api/openapi.yaml) | The admin API contract (OpenAPI 3) |
| [Helm chart](./helm/dockyard/README.md), [Terraform](./terraform/README.md) | Deployment |

Upgrading from 0.10 or earlier: the container no longer runs as root, see the [changelog](./CHANGELOG.md#upgrading).

## Development

You need Go 1.26+ and Node.js 22+.

```bash
cp .env.example .env
make run       # server on :8080, reads .env
make ui-dev    # console with hot reload on :5173
make test lint
```

To send a change, read [CONTRIBUTING.md](./CONTRIBUTING.md). `make release` builds the console and embeds it in the binary.

## License

MIT, see [LICENSE](./LICENSE).
