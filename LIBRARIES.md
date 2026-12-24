# Libraries: Maven and npm

**[🇫🇷 Version française](./LIBRARIES.fr.md)**

Dockyard can host your private Java, Kotlin, JavaScript and TypeScript libraries next to your Docker images. You publish with the usual tool, and projects install them like any other dependency.

- [Turn it on](#turn-it-on)
- [Create the accounts](#create-the-accounts)
- [Gradle](#gradle) · [Maven](#maven) · [npm](#npm-pnpm-yarn) · [GitHub Actions](#github-actions)
- [Cache Maven Central and npmjs](#cache-maven-central-and-npmjs)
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
| `ci-libraries` | Pusher | `pkg/maven/com/example/*`, `pkg/npm/scoped/my-team/*` |
| `read-libraries` | Reader | `pkg/*` |

The username is `robot+ci-libraries`; the secret is shown once. On your own machine, your username with your password or CLI secret works too.

Repository patterns use the internal name of a library:

| Library | Repository |
|---|---|
| Maven `com.example:auth` | `pkg/maven/com/example/auth` |
| npm `@my-team/auth` | `pkg/npm/scoped/my-team/auth` |
| npm `auth` | `pkg/npm/plain/auth` |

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
          format: gradle        # or maven, npm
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
| `format` | `gradle`, `maven` or `npm` |
| `username`, `token` | The robot account, and its secret if it has one |
| `audience` | Without a token, the audience set on the robot |
| `path` | Project directory, `.` by default |
| `npm-tag` | npm dist-tag; by default `latest`, or `next` for a pre-release |

For Maven, the action provides the `settings.xml` when the project has none; the repository's `<id>` must then be `dockyard`.

## Cache Maven Central and npmjs

```env
PACKAGES_MAVEN_UPSTREAM=https://repo.maven.apache.org/maven2
PACKAGES_NPM_UPSTREAM=https://registry.npmjs.org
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

Public and private libraries keep separate addresses on purpose: someone who publishes a public package under the name of one of yours cannot get it into your builds. The cache also refuses any library, and any npm scope, that is published here. Any account may read it.

Gradle plugins come from their own portal, which is not cached. `npm audit` is not relayed.

## Scan dependencies

With `SCAN_ENABLED=true`, an administrator can scan a version from the library's page, and *Security → scan on push* covers new versions. The results join those of the images on the *Vulnerabilities* page.

- **Maven, Gradle**: the dependencies declared in the POM and those they bring along. Trivy reads their POMs on Maven Central; with `TRIVY_OFFLINE=true` only the declared ones are checked. The same happens, and the scan is marked *Partial*, when Maven Central limits the requests.
- **npm**: the lowest version each range of `package.json` accepts. `^4.17.0` is reported if 4.17.0 is vulnerable, because the package lets its users keep it: raise the range.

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
| npm downloads from the wrong address | `PACKAGES_PUBLIC_URL` is not the address clients use |

## Operations

- **Storage.** A version is an OCI manifest in `pkg/…` whose layers are the files. The usual garbage collection, S3 bucket and quotas apply.
- **Index.** SQLite holds a copy of the names and checksums. After restoring files without their database, rebuild it with `dockyard-cli libraries reindex`.
- **Events.** Webhooks can subscribe to `package`, sent when the first file of a version arrives. Publications also appear in the audit log.
