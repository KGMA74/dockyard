#!/usr/bin/env bash
# Checks what the three publications of the CI job left on the server, with a
# read-only account and empty caches. Expects DOCKYARD_URL, DOCKYARD_USER and
# DOCKYARD_TOKEN (reader), and PUSH_USER / PUSH_TOKEN (pusher).
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

echo "== Gradle installs both Java libraries from an empty cache"
mkdir -p "$work/app/src/main/java"
echo 'rootProject.name = "app"' > "$work/app/settings.gradle.kts"
cat > "$work/app/build.gradle.kts" <<'EOF'
plugins { application }
application { mainClass = "App" }
repositories {
    // Maven Central, through Dockyard's cache: nothing else is configured.
    maven {
        url = uri(System.getenv("DOCKYARD_URL") + "/cache/maven")
        isAllowInsecureProtocol = true
        credentials {
            username = System.getenv("DOCKYARD_USER")
            password = System.getenv("DOCKYARD_TOKEN")
        }
    }
    maven {
        url = uri(System.getenv("DOCKYARD_URL") + "/maven")
        isAllowInsecureProtocol = true
        credentials {
            username = System.getenv("DOCKYARD_USER")
            password = System.getenv("DOCKYARD_TOKEN")
        }
        content { includeGroup("bf.kgmadev") }
    }
}
dependencies {
    implementation("bf.kgmadev:e2e-maven:1.+")
    implementation("bf.kgmadev:e2e-gradle:1.0.0")
    implementation("org.slf4j:slf4j-api:2.0.16")
}
EOF
cat > "$work/app/src/main/java/App.java" <<'EOF'
public class App {
    public static void main(String[] args) {
        System.out.println(bf.kgmadev.e2e.FromMaven.hello() + org.slf4j.Logger.ROOT_LOGGER_NAME);
    }
}
EOF
out="$(cd "$work/app" && gradle -q run --gradle-user-home "$work/gradle-home")"
grep -q "from maven, from gradle" <<< "$out"

echo "== npm installs from an empty cache"
mkdir "$work/npm" && cp "$here/npm/.npmrc" "$work/npm/"
export DOCKYARD_NPM_AUTH
DOCKYARD_NPM_AUTH="$(printf '%s:%s' "$DOCKYARD_USER" "$DOCKYARD_TOKEN" | base64 -w0)"
(cd "$work/npm" && npm init -y > /dev/null && npm install --cache "$work/npm-cache" @kgmadev/e2e &&
  [ "$(node -p 'require("@kgmadev/e2e")')" = "from npm" ])

echo "== npm installs public packages through the cache"
printf 'registry=%s/cache/npm/\n%s/cache/npm/:_auth=${DOCKYARD_NPM_AUTH}\n' "$DOCKYARD_URL" "${DOCKYARD_URL#http:}" >> "$work/npm/.npmrc"
(cd "$work/npm" && npm install --no-audit --cache "$work/npm-cache" is-odd@3.0.1 &&
  [ "$(node -p 'require("is-odd")(3)')" = true ] &&
  ! grep -q registry.npmjs.org package-lock.json)

status() { curl -s -o /dev/null -w '%{http_code}' "$@"; }
jar="$DOCKYARD_URL/maven/bf/kgmadev/e2e-gradle/1.0.0/e2e-gradle-1.0.0.jar"
expect() {
  local want=$1 what=$2 got
  shift 2
  got="$(status "$@")"
  [ "$got" = "$want" ] || { echo "$what: HTTP $got, expected $want" >&2; exit 1; }
  echo "== $what: $got"
}
expect 401 "reading without an account" "$jar"
expect 403 "publishing with a read-only account" -u "$DOCKYARD_USER:$DOCKYARD_TOKEN" -T "$here/npm/index.js" "$jar"
expect 409 "changing a published file" -u "$PUSH_USER:$PUSH_TOKEN" -T "$here/npm/index.js" "$jar"
expect 403 "asking the public cache for a private library" -u "$DOCKYARD_USER:$DOCKYARD_TOKEN" "$DOCKYARD_URL/cache/npm/@kgmadev/e2e"
expect 401 "reading the public cache without an account" "$DOCKYARD_URL/cache/npm/is-odd"
expect 403 "docker push into pkg/" -u "$PUSH_USER:$PUSH_TOKEN" -X POST "$DOCKYARD_URL/v2/pkg/x/blobs/uploads/"
