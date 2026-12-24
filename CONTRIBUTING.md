# Contributing

## Set up

Go (version in `go.mod`) and Node 22 or later.

```bash
cp .env.example .env      # set JWT_SECRET, AUTH_USERNAME and AUTH_PASSWORD
make ui                   # build the console, embedded in the binary
make run                  # http://localhost:8080
make ui-dev               # console with live reload, next to make run
```

## Before opening a pull request

```bash
make test lint
cd ui && npm run lint && npm test && npm run build
```

- **Storage**: a change to a backend comes with a test in `internal/storage/storagetest`, which runs against local storage and S3. Set `DOCKYARD_TEST_S3_ENDPOINT`, `_ACCESS_KEY` and `_SECRET_KEY` to include S3.
- **Admin API**: update `api/openapi.yaml`, then `cd ui && npm run gen-api`. CI fails when they disagree.
- **Console text**: every key exists in both `ui/src/locales/en.json` and `fr.json`.
- **Database**: add a new file in `internal/store/migrations`, never edit a released one.
- **Behaviour people will notice**: a line under *Unreleased* in [CHANGELOG.md](./CHANGELOG.md).

Commit messages follow [Conventional Commits](https://www.conventionalcommits.org): `feat(scan): …`, `fix(storage): …`.

Security problems are reported privately, see [SECURITY.md](./SECURITY.md).
