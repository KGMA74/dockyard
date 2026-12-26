# Changelog

Notable changes, in the format of [Keep a Changelog](https://keepachangelog.com). Versions follow [semantic versioning](https://semver.org). Versions up to 0.10.1 are described on the [releases page](https://github.com/KGMA74/dockyard/releases).

## Unreleased

## 0.11.3 - 2026-12-26

### Added

- `dockyard-cli login <address>` signs in through the browser: approve the code shown in the terminal, with a password or any single sign-on. `--no-browser` prints the address to open elsewhere, and `-u` with `--password-stdin` or `DOCKYARD_PASSWORD` stays for scripts.
- Activity: one search over accounts, repositories, libraries and addresses, by part of the name, and a view of failures only. Both stay in the address of the page.
- A vulnerability is accepted from the vulnerabilities page itself, its number already filled in.
- The sign-in page says when a session has expired.

### Security

- The console's 30-day session moves to a cookie that scripts cannot read. Open sessions move to it by themselves.
- The access token no longer appears in the address of the live event feed, where proxies wrote it to their logs.
- Content-Security-Policy with Trusted Types, Permissions-Policy, and API answers that are never cached.
- HSTS and Cross-Origin-Opener-Policy are also sent behind a proxy that terminates HTTPS (`X-Forwarded-Proto`). Browsers then refuse plain HTTP for that host name for a year, on every port.
- Signing out ends the session even when the access token has already expired.

### Fixed

- On a phone: the account card hid the user name, and the activity, robot and session tables were cut off.
- Requesting a scan showed up twice in the activity.
- Two tabs renewing the session at the same moment could sign the account out.
- Long names wrap after a separator instead of in the middle of a word, and the vulnerabilities page no longer hides the tag on a phone.

### Changed

- Less scrolling: finished setup steps take one line, empty sections are compact, and long session lists open on demand.

## 0.11.2 - 2026-12-26

### Added

- PHP packages, those of Laravel included: installed with Composer, published from git with `dockyard-cli libraries publish .` or the GitHub Action. See [LIBRARIES.md](./LIBRARIES.md#composer).
- Go modules: the server is a module proxy (`GOPROXY`), published to in the same way, with the checksums Go finds in git. See [LIBRARIES.md](./LIBRARIES.md#go).
- `dockyard-cli libraries publish`: publish a Maven POM with its jars, an npm tarball or Python wheels and sdists, with a robot account, as in CI.
- Robot accounts can be edited (description, role, repositories, expiry, sign-in rule), from the console or `PUT /api/admin/robots/:id`. Their name and secret stay.
- A robot without a secret can serve several GitHub repositories: a claim of its rule takes a list of values, one of which must match.
- `dockyard-cli libraries versions` and `dockyard-cli scans` (`list`, `show`, `run --wait --fail-on`, `report --format json|csv|pdf`), for images and libraries alike. Libraries are named as their build tool names them: `com.example:auth`, `@team/auth`, `pypi:my-lib`.

### Fixed

- Vulnerabilities, by risk: a tag pushed again (latest) showed once per digest it ever had. Only the scan of the digest the tag points to now counts.
- Largest repositories showed 0 B for multi-platform images: their size is now that of their platforms, a shared layer counted once.
- On S3, the repository count included libraries (local storage already left them out).
- Activity: creating, editing, rotating or deleting a robot account, and creating a user, now name the account instead of "—".
- The scans list and the vulnerabilities page show the format of a library: two formats can share a name. Their texts and columns speak of images and libraries.
- The storage trend ends on today's size, not on the last sample (taken every 6 hours).
- Chat webhooks (Slack, Discord) say which format a published library is in.

### Changed

- Long forms in the console keep their title and buttons in view and scroll their fields. The new user and new robot account forms are wider, with fields side by side.

## 0.11.1 - 2026-12-25

### Added

- Python packages: publish with `twine` or `uv`, install with `pip` or `uv`. See [LIBRARIES.md](./LIBRARIES.md#python).
- Rust crates: publish, install, search and yank with Cargo. See [LIBRARIES.md](./LIBRARIES.md#cargo).
- A cache of PyPI (`PACKAGES_PYPI_UPSTREAM`), which refuses the names published here: `pip` cannot be handed a public package in place of a private one.
- The GitHub Action publishes both formats, and scans cover their dependencies.
- `package` events and webhooks carry `repo`, the library's repository: two formats can share a name.

### Fixed

- Accounts limited to some repositories did not see Maven and scoped npm publications appear live in the console.
- Sending a published npm version again with another `package.json` changed what the index said until the next rebuild.

## 0.11.0 - 2026-12-24

### Upgrading

- **The container no longer runs as root** but as user 65532. The Helm chart converts an existing volume by itself. With plain Docker, convert it once, with the server stopped:

  ```bash
  docker run --rm --user 0 -v dockyard-data:/data -e REGISTRY_STORAGE_PATH=/data \
    ghcr.io/kgma74/dockyard:0.11.0 fix-permissions
  ```

  A bind-mounted directory needs the same. Without it, the server stops at startup and says so.
- `pkg/` is reserved for libraries. An image whose name starts with it can no longer be pushed or pulled.
- Listing the tags of an unknown repository answers 404 instead of an empty list.

### Added

- Maven and npm libraries next to the images, with a page in the console, publish and install guides, and a GitHub Action. Off by default. See [LIBRARIES.md](./LIBRARIES.md).
- Registry API: interrupted pulls and pushes resume, lists are paginated, layers are shared between repositories, and `/v2/<name>/referrers/<digest>` lists signatures, SBOMs and attestations. The OCI conformance suite runs in CI.
- Robot accounts without a secret, opened by GitHub Actions, Thil Gate or any OpenID Connect issuer.
- Immutable tags: a protected tag can no longer be moved to another image.
- Nightly backup of the database to S3, with a restore command and an automatic restore on an empty volume.
- A cache of Maven Central and npmjs, at addresses separate from the private libraries.
- Vulnerability scans of the dependencies of Maven and npm libraries.
- Released images, charts and CLI checksums are signed. Images carry an SBOM and their build provenance. See [SECURITY.md](./SECURITY.md).
- Nightly clean-up of old scans, Trivy's layer cache and finished deliveries.

### Changed

- Go 1.27, React 19.3, and up-to-date dependencies.
- Trivy 0.56.2 → 0.77.0, pinned by digest.
- The Helm chart drops all capabilities and mounts the root filesystem read-only.
- Deleting an image also deletes what was attached to it.

### Fixed

- Deleting the repository `team` also deleted `team/app`.
- Trivy's databases were never refreshed when `REGISTRY_STORAGE_PATH` was left at its default.
- Deleting a multi-arch image deleted platforms that had a tag of their own.
