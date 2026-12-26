# Libraries: Maven, npm, Python, Rust, PHP and Go

**[🇫🇷 Version française](./LIBRARIES.fr.md)**

Dockyard can host your private Java, Kotlin, JavaScript, TypeScript, Python, Rust, PHP and Go libraries next to your Docker images. You publish with the usual tool, and projects install them like any other dependency.

- [Turn it on](#turn-it-on)
- [Create the accounts](#create-the-accounts)
- [Gradle](#gradle) · [Maven](#maven) · [npm](#npm-pnpm-yarn) · [Python](#python) · [Cargo](#cargo) · [Composer](#composer) · [Go](#go) · [GitHub Actions](#github-actions)
- [Cache the public registries](#cache-the-public-registries)
- [Rules worth knowing](#rules-worth-knowing)
- [When it does not work](#when-it-does-not-work)
- [Operations](#operations)

The console shows the same files on its *Libraries* page, with your address and names filled in.

## Turn it on

```env
PACKAGES_ENABLED=true
PACKAGES_PUBLIC_URL=https://registry.example.com   # the address build tools use, no path
PACKAGES_MAX_UPLOAD_MB=100
```

With Helm: `libraries.enabled=true` and `libraries.publicURL`. This needs `REGISTRY_MODE=embedded`.

Image names starting with `pkg/` become reserved: check that you have none first.

## Create the accounts

In the console, *Access → New robot account*. Two are enough to start:

| Robot | Role | Repositories |
|---|---|---|
| `ci-libraries` | Pusher | `pkg/maven/com/example/*`, `pkg/npm/scoped/my-team/*`, `pkg/pypi/my-team-*`, `pkg/cargo/my-team-*`, `pkg/composer/my-team/*`, `pkg/go/github.com/my-team/*` |
| `read-libraries` | Reader | `pkg/*` |

The username is `robot+ci-libraries`; the secret is shown once. On your own machine, your username with your password or CLI secret works too.

Repository patterns use the internal name of a library:

| Library | Repository |
|---|---|
| Maven `com.example:auth` | `pkg/maven/com/example/auth` |
| npm `@my-team/auth` | `pkg/npm/scoped/my-team/auth` |
| npm `auth` | `pkg/npm/plain/auth` |
| Python `my-lib` | `pkg/pypi/my-lib` |
| Rust `my-lib` | `pkg/cargo/my-lib` |
| PHP `my-team/my-lib` | `pkg/composer/my-team/my-lib` |
| Go `github.com/My-Team/my-lib` | `pkg/go/github.com/my-team/my-lib` (lowercase) |

Every example below reads the credentials from the environment:

```bash
export DOCKYARD_USER='robot+ci-libraries'
export DOCKYARD_TOKEN='<secret>'
```

## Gradle

**Publish**, in `build.gradle.kts`, then run `./gradlew publish`:

```kotlin
plugins {
    `java-library`
    `maven-publish`
}

group = "com.example"
version = "1.0.0"

publishing {
    publications { create<MavenPublication>("lib") { from(components["java"]) } }
    repositories {
        maven {
            name = "dockyard"
            url = uri("https://registry.example.com/maven")
            credentials {
                username = System.getenv("DOCKYARD_USER")
                password = System.getenv("DOCKYARD_TOKEN")
            }
        }
    }
}
```

**Install:**

```kotlin
repositories {
    mavenCentral()
    exclusiveContent {
        forRepository {
            maven {
                url = uri("https://registry.example.com/maven")
                credentials {
                    username = System.getenv("DOCKYARD_USER")
                    password = System.getenv("DOCKYARD_TOKEN")
                }
            }
        }
        filter { includeGroup("com.example") }
    }
}

dependencies { implementation("com.example:auth:1.0.0") }
```

`exclusiveContent` matters: `com.example` is then only ever looked up in Dockyard. Nobody can publish a library of the same name elsewhere and have your build pick it up, and Dockyard does not receive the names of your other dependencies.

## Maven

Commit `.mvn/settings.xml`; it holds no secret:

```xml
<settings>
  <servers>
    <server>
      <id>dockyard</id>
      <username>${env.DOCKYARD_USER}</username>
      <password>${env.DOCKYARD_TOKEN}</password>
    </server>
  </servers>
</settings>
```

**Publish**, in `pom.xml`, then run `mvn deploy -s .mvn/settings.xml`:

```xml
<distributionManagement>
  <repository>
    <id>dockyard</id>
    <url>https://registry.example.com/maven</url>
  </repository>
</distributionManagement>
```

**Install**, in `pom.xml`, then build with the same `-s .mvn/settings.xml`:

```xml
<repositories>
  <repository>
    <id>dockyard</id>
    <url>https://registry.example.com/maven</url>
  </repository>
</repositories>
```

## npm, pnpm, Yarn

In the project's `.npmrc`, which holds no secret either:

```ini
@my-team:registry=https://registry.example.com/npm/
//registry.example.com/npm/:_auth=${DOCKYARD_NPM_AUTH}
```

npm wants the credentials joined and encoded:

```bash
export DOCKYARD_NPM_AUTH=$(printf '%s:%s' "$DOCKYARD_USER" "$DOCKYARD_TOKEN" | base64 -w0)

npm publish                    # publish
npm publish --tag beta         # publish without moving "latest"
npm install @my-team/auth      # install
npm dist-tag add @my-team/auth@1.1.0 latest
```

Only the `@my-team` scope goes to Dockyard; everything else still comes from npmjs. Prefer a scoped name: it is what makes this split possible. pnpm reads the same `.npmrc`, and so does Yarn 1; Yarn 2 and later use their own `.yarnrc.yml`.

## Python

**Publish** with twine:

```bash
export TWINE_REPOSITORY_URL=https://registry.example.com/pypi/
export TWINE_USERNAME="$DOCKYARD_USER"
export TWINE_PASSWORD="$DOCKYARD_TOKEN"

python -m build && twine upload dist/*
```

or with uv:

```bash
UV_PUBLISH_URL=https://registry.example.com/pypi/ \
UV_PUBLISH_USERNAME="$DOCKYARD_USER" UV_PUBLISH_PASSWORD="$DOCKYARD_TOKEN" uv publish
```

**Install.** Put the credentials in `~/.netrc`, which pip and uv both read, and keep that file out of the project:

```
machine registry.example.com
login robot+read-libraries
password <secret>
```

With **pip**, in `requirements.txt`:

```
--index-url https://registry.example.com/pypi/simple/
--extra-index-url https://registry.example.com/cache/pypi/simple/

my-lib==1.0.0
```

The second address is the [cache of PyPI](#cache-the-public-registries), and it matters: given several indexes, pip takes the highest version of all. With `https://pypi.org/simple/` in its place, anyone who publishes a higher `my-lib` there gets into your builds. The cache refuses every name that is published here. If you do not turn it on, keep `--index-url` alone, for projects that only use private packages.

With **uv**, in `pyproject.toml`:

```toml
[[tool.uv.index]]
name = "dockyard"
url = "https://registry.example.com/pypi/simple/"

[[tool.uv.index]]
name = "public"
url = "https://registry.example.com/cache/pypi/simple/"
default = true
```

uv stops at the first index that knows a package. Without the cache, leave the second block out: uv then goes to PyPI for what is not here.

Python ignores case and separators in names: `My_Lib`, `my.lib` and `my-lib` are one package, stored as `my-lib`. Versions must be in their normalized form (`1.0.0rc1`, not `1.0.0-rc1`), which build tools produce by themselves.

## Cargo

Commit `.cargo/config.toml`; it holds no secret:

```toml
[registries.dockyard]
index = "sparse+https://registry.example.com/cargo/index/"
credential-provider = "cargo:token"
```

Cargo wants the credentials joined and encoded, after the word `Basic`:

```bash
export CARGO_REGISTRIES_DOCKYARD_TOKEN="Basic $(printf '%s:%s' "$DOCKYARD_USER" "$DOCKYARD_TOKEN" | base64 -w0)"

cargo publish --registry dockyard                # publish
cargo add my-lib --registry dockyard             # install
cargo search --registry dockyard my               # search among those you may read
cargo yank --registry dockyard my-lib@1.0.0      # withdraw: new projects no longer get it
```

crates.io stays the default registry, and only the crates you mark `registry = "dockyard"` come from here. A crate that depends on public ones needs nothing more. Crate names must be lowercase.

A yanked version can still be downloaded by the projects that already lock it. `cargo yank --undo` brings it back, and the pusher role is enough for both.

## Composer

This covers Laravel packages, which are ordinary Composer packages. Composer has no publish command, so [`dockyard-cli`](https://github.com/KGMA74/dockyard/releases/latest) does it. From the package's directory:

```bash
export DOCKYARD_SERVER=https://registry.example.com

git tag v1.0.0
dockyard-cli libraries publish .                   # the version is the tag of the commit
dockyard-cli libraries publish . --version 1.0.0   # or give it
```

The last commit is what is published, never a file that is not in git. As with Packagist, `export-ignore` in `.gitattributes` leaves files out. Do not write the version in `composer.json`.

**Install.**

```bash
composer config --global http-basic.registry.example.com "$DOCKYARD_USER" "$DOCKYARD_TOKEN"
composer config repositories.dockyard composer https://registry.example.com/composer
composer require my-team/my-lib
```

The first line writes to your account, the second to `composer.json`, which you commit. Composer takes a package from the first repository that has it, and this one comes before Packagist: a public package of the same name cannot take its place.

Versions are written `1.2.0`, or `1.2.0-rc.1` for a pre-release (`alpha`, `beta`, `rc`).

## Go

Go has no publish command either. From the module's directory:

```bash
export DOCKYARD_SERVER=https://registry.example.com

git tag v1.0.0
dockyard-cli libraries publish .                   # the version is the tag of the commit
dockyard-cli libraries publish . --version v1.0.0  # or give it
```

Here too the last commit is published, without `vendor/` nor the modules nested in it. The result is the one Go would build from git: `go.sum` stays the same whether a module comes from here or from its repository.

**Install.** The credentials go in `~/.netrc`, as `machine registry.example.com`, `login` and `password` (see [Python](#python)). With a port in the address, write it there too. Then:

```bash
go env -w GOPROXY=https://registry.example.com/go,https://proxy.golang.org,direct
go env -w GONOSUMDB='github.com/my-team/*'

go get github.com/my-team/my-lib@latest
```

- **`GONOSUMDB`** keeps your modules out of Go's public checksum database, which cannot know them.
- **`GOPRIVATE` must not cover them**: it tells Go to skip every proxy, this one included. If you need it, add `go env -w GONOPROXY=none`.
- **HTTPS is required**: Go sends no credentials over plain HTTP.
- From v2 on, the module path ends with `/v2`, as Go wants it.

## GitHub Actions

Store `DOCKYARD_USER` and `DOCKYARD_TOKEN` as repository secrets, then publish on every version tag:

```yaml
on:
  push:
    tags: ["v*"]

jobs:
  publish:
    runs-on: ubuntu-latest
    permissions: { contents: read }
    steps:
      - uses: actions/checkout@v4
      - uses: actions/setup-java@v4
        with: { distribution: temurin, java-version: "21" }
      - uses: KGMA74/dockyard/.github/actions/publish@main   # pin it to a commit
        with:
          format: gradle        # or maven, npm, pypi, cargo, composer, go
          username: ${{ secrets.DOCKYARD_USER }}
          token: ${{ secrets.DOCKYARD_TOKEN }}
```

### Without a secret

Create the robot with *Sign-in: GitHub Actions, no secret* and name your GitHub repository. GitHub then signs a token for each run, and there is nothing to store or renew:

```yaml
    permissions: { contents: read, id-token: write }
    steps:
      # …
      - uses: KGMA74/dockyard/.github/actions/publish@main
        with:
          format: gradle
          username: robot+ci-libraries
          audience: https://registry.example.com   # as set on the robot
```

Limit it to `refs/tags/v*` if only version tags may publish. An agent or a service with an account at Thil Gate, or any OpenID Connect provider, works the same way: its access token is the password of the robot. The token must contain the robot's audience: in Keycloak, add an *audience* mapper to the client.

| Input | |
|---|---|
| `format` | `gradle`, `maven`, `npm`, `pypi`, `cargo`, `composer` or `go` |
| `username`, `token` | The robot account, and its secret if it has one |
| `audience` | Without a token, the audience set on the robot |
| `url` | The registry's address, for `pypi`, `composer` and `go`: the other tools read it from the project |
| `version` | For `composer` and `go`. By default, the git tag |
| `path` | Project directory, `.` by default |
| `npm-tag` | npm dist-tag; by default `latest`, or `next` for a pre-release |

For Maven, the action provides the `settings.xml` when the project has none; the repository's `<id>` must then be `dockyard`. For Python, it uploads what is in `dist/`, or builds it first. For Cargo, the registry must be named `dockyard` in `.cargo/config.toml`. For PHP and Go, it downloads `dockyard-cli` and checks it.

## Cache the public registries

```env
PACKAGES_MAVEN_UPSTREAM=https://repo.maven.apache.org/maven2
PACKAGES_NPM_UPSTREAM=https://registry.npmjs.org
PACKAGES_PYPI_UPSTREAM=https://pypi.org
```

Dockyard then serves public libraries too, from a cache on its volume. Builds get faster, and what was already downloaded stays available when the public registry is down. Use these addresses instead of the public ones:

```kotlin
repositories {
    maven {
        url = uri("https://registry.example.com/cache/maven")   // instead of mavenCentral()
        credentials { username = System.getenv("DOCKYARD_USER"); password = System.getenv("DOCKYARD_TOKEN") }
    }
}
```

```ini
# .npmrc
registry=https://registry.example.com/cache/npm/
//registry.example.com/cache/npm/:_auth=${DOCKYARD_NPM_AUTH}
```

For Python, see [above](#python).

Public and private libraries keep separate addresses on purpose: someone who publishes a public package under the name of one of yours cannot get it into your builds. The cache also refuses any library, and any npm scope, that is published here. Any account may read it.

Gradle plugins come from their own portal, which is not cached. `npm audit` is not relayed. crates.io is not cached: Cargo keeps the two registries apart by itself. Nor are Packagist and Go modules: Composer and Go look here first by themselves.

## Scan dependencies

With `SCAN_ENABLED=true`, an administrator can scan a version from the library's page, and *Security → scan on push* covers new versions. The results join those of the images on the *Vulnerabilities* page.

- **Maven, Gradle**: the dependencies declared in the POM and those they bring along. Trivy reads their POMs on Maven Central; with `TRIVY_OFFLINE=true` only the declared ones are checked. The same happens, and the scan is marked *Partial*, when Maven Central limits the requests.
- **npm**: the lowest version each range of `package.json` accepts. `^4.17.0` is reported if 4.17.0 is vulnerable, because the package lets its users keep it: raise the range.
- **Python, Cargo**: the same, from the declared dependencies. Extras, and crates used only by tests, are left out.
- **Composer**: the same, without `require-dev`.
- **Go**: the exact versions of `go.mod`, indirect ones included.

The library's own code is not analysed, and a vulnerable library is never blocked. The rule that blocks pulls applies to images.

## Rules worth knowing

- **A published version never changes.** Sending the same files again passes, so a failed job can be retried. Different content is refused with `409`: publish a new version.
- **A rebuilt jar is rarely identical**, because it contains timestamps. To retry a publication from a fresh build, make archives reproducible in Gradle:
  ```kotlin
  tasks.withType<AbstractArchiveTask>().configureEach {
      isPreserveFileTimestamps = false
      isReproducibleFileOrder = true
  }
  ```
- **A wheel or a source archive rebuilt later** may differ too: send the files of the first build again, or publish a new version. Cargo refuses by itself to send a version twice.
- **`-SNAPSHOT` is not supported.** Publish `1.0.0-rc.1`.
- **Reading always needs an account**, even when images are open to anonymous pulls.
- **`+` is not allowed in versions**, and `tags` and `manifests` cannot be part of a name.
- **Retention and replication ignore libraries.** Only an administrator deletes a version, from the console.

## When it does not work

| You see | Cause |
|---|---|
| `401` | Wrong or expired credentials, or environment variables not set |
| `403` | The robot's repository patterns do not cover this library, or it is a reader. The message names the repository |
| `404` on install | Not published, or the group or scope is misspelled |
| `409` | This version exists with different content |
| `413` | File larger than `PACKAGES_MAX_UPLOAD_MB`, or than your proxy allows |
| `507` | Quota reached |
| Gradle refuses the address | The registry is served over plain HTTP: use HTTPS, or `isAllowInsecureProtocol = true` for a local test |
| pip ignores the address | The registry is served over plain HTTP: use HTTPS, or `--trusted-host` for a local test |
| pip does not find a public dependency | Only the private index is configured: turn the cache on and add its address |
| Go answers 401 | The address is in HTTP, or the port is missing in `~/.netrc` |
| Go goes to GitHub instead of here | `GOPRIVATE` covers the module: see [Go](#go) |
| npm, pip or Cargo downloads from the wrong address | `PACKAGES_PUBLIC_URL` is not the address clients use |

## Operations

- **Storage.** A version is an OCI manifest in `pkg/…` whose layers are the files. The usual garbage collection, S3 bucket and quotas apply.
- **Index.** SQLite holds a copy of the names and checksums. After restoring files without their database, rebuild it with `dockyard-cli libraries reindex`.
- **Events.** Webhooks can subscribe to `package`, sent when the first file of a version arrives. Publications also appear in the audit log.
