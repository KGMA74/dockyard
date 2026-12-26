# Security policy

## Reporting a vulnerability

Report it privately through [GitHub security advisories](https://github.com/KGMA74/dockyard/security/advisories/new), not in a public issue. Say which version, how it is deployed (mode, storage, authentication), and how to reproduce it.

## Supported versions

Fixes go into the latest release. There are no maintenance branches: upgrade to get them.

## What protects the console

- The page only runs its own scripts, never builds HTML from text, and cannot be framed (Content-Security-Policy with Trusted Types).
- The 30-day session is in an `HttpOnly`, `SameSite=Strict` cookie that no script can read. The access token the page holds lasts 15 minutes.
- Tokens are not put in URLs, and API answers are never cached.
- Over HTTPS, directly or behind a proxy that sends `X-Forwarded-Proto`, browsers are told to refuse plain HTTP for this host for a year (HSTS).

## Checking what you run

Images, Helm charts and CLI checksums released after 0.10.1 are signed by the release workflow of this repository, without a long-lived key. With [cosign](https://docs.sigstore.dev/cosign/system_config/installation/):

```bash
cosign verify ghcr.io/kgma74/dockyard:<version> \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  --certificate-identity-regexp '^https://github.com/KGMA74/dockyard/\.github/workflows/release\.yml@'
```

For the chart, use `ghcr.io/kgma74/charts/dockyard:<version>` and `helm-release\.yml`. For the CLI, from the release page:

```bash
cosign verify-blob checksums.txt --bundle checksums.txt.sigstore.json \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  --certificate-identity-regexp '^https://github.com/KGMA74/dockyard/\.github/workflows/release\.yml@'
sha256sum --check --ignore-missing checksums.txt
```

Each image also carries its SBOM and build provenance:

```bash
docker buildx imagetools inspect ghcr.io/kgma74/dockyard:<version> --format '{{ json .SBOM }}'
```
