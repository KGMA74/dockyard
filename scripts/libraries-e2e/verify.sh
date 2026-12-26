#!/usr/bin/env bash
# Checks what the publications of the CI job left on the server, with a
# read-only account and empty caches. Expects DOCKYARD_URL, DOCKYARD_USER and
# DOCKYARD_TOKEN (reader), and PUSH_USER / PUSH_TOKEN (pusher).
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
work="$(mktemp -d)"
front=
trap '[ -z "$front" ] || kill "$front"; chmod -R u+w "$work"; rm -rf "$work"' EXIT
# HOME changes below, and with it where rustup looks for its toolchain.
export RUSTUP_HOME="${RUSTUP_HOME:-$HOME/.rustup}"
cargo="$(command -v cargo)"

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

echo "== pip installs a private package, and its public dependency through the cache"
export HOME="$work/home" && mkdir "$HOME"
printf 'machine localhost\nlogin %s\npassword %s\n' "$DOCKYARD_USER" "$DOCKYARD_TOKEN" > "$HOME/.netrc"
chmod 600 "$HOME/.netrc"
python3 -m venv "$work/venv"
"$work/venv/bin/pip" --isolated install -q --no-cache-dir \
  --index-url "$DOCKYARD_URL/pypi/simple/" --extra-index-url "$DOCKYARD_URL/cache/pypi/simple/" kgmadev-e2e
[ "$("$work/venv/bin/python" -c 'import kgmadev_e2e, six; print(kgmadev_e2e.hello())')" = "from python" ]

echo "== Cargo installs from an empty cache"
mkdir -p "$work/rust/src" && cp -r "$here/cargo/.cargo" "$work/rust/"
printf '[package]\nname = "app"\nversion = "0.1.0"\nedition = "2021"\n[dependencies]\nkgmadev-e2e = { version = "1.0.0", registry = "dockyard" }\n' > "$work/rust/Cargo.toml"
echo 'fn main() { println!("{}", kgmadev_e2e::hello()) }' > "$work/rust/src/main.rs"
CARGO_REGISTRIES_DOCKYARD_TOKEN="Basic $(printf '%s:%s' "$DOCKYARD_USER" "$DOCKYARD_TOKEN" | base64 -w0)"
export CARGO_REGISTRIES_DOCKYARD_TOKEN
[ "$(cd "$work/rust" && CARGO_HOME="$work/cargo-home" "$cargo" run -q)" = "from rust" ]

echo "== Composer installs a private package, and its public dependency from Packagist"
host="${DOCKYARD_URL#*://}"
export COMPOSER_HOME="$work/composer-home"
mkdir -p "$work/php" "$COMPOSER_HOME"
(
  cd "$work/php"
  echo '{"name":"ci/app","version":"1.0.0"}' > composer.json
  composer config repositories.dockyard composer "$DOCKYARD_URL/composer"
  composer config secure-http false
  composer config --global "http-basic.$host" "$DOCKYARD_USER" "$DOCKYARD_TOKEN"
  composer require -q --no-interaction kgmadev/e2e:1.0.0
  [ "$(php -r 'require "vendor/autoload.php"; interface_exists(Psr\Log\LoggerInterface::class) || exit(1); echo Kgmadev\E2e\Hello::hi();')" = "from php" ]
)

echo "== Go installs from an empty cache, over HTTPS"
openssl req -x509 -newkey rsa:2048 -nodes -keyout "$work/key.pem" -out "$work/cert.pem" -days 1 \
  -subj /CN=localhost -addext subjectAltName=DNS:localhost 2> /dev/null
(cd "$here/tls" && go build -o "$work/tlsfront" .)
"$work/tlsfront" localhost:5443 "$DOCKYARD_URL" "$work/cert.pem" "$work/key.pem" &
front=$!
printf 'machine localhost:5443\nlogin %s\npassword %s\n' "$DOCKYARD_USER" "$DOCKYARD_TOKEN" > "$HOME/.netrc"
mkdir -p "$work/go"
printf 'module app\n\ngo 1.21\n' > "$work/go/go.mod"
printf 'package main\n\nimport (\n\t"fmt"\n\n\t"example.com/KGMAdev/e2e"\n)\n\nfunc main() { fmt.Println(e2e.Hello()) }\n' > "$work/go/main.go"
sleep 1
[ "$(
  cd "$work/go"
  export GOMODCACHE="$work/gomod" GOPROXY=https://localhost:5443/go GONOSUMDB='example.com/*' SSL_CERT_FILE="$work/cert.pem"
  go get example.com/KGMAdev/e2e@latest >&2 && go run .
)" = "from go" ]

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
expect 403 "asking the public cache for a private Python package" -u "$DOCKYARD_USER:$DOCKYARD_TOKEN" "$DOCKYARD_URL/cache/pypi/simple/kgmadev-e2e/"
expect 404 "an unknown Python package" -u "$PUSH_USER:$PUSH_TOKEN" "$DOCKYARD_URL/pypi/simple/requests/"
expect 401 "reading the public cache without an account" "$DOCKYARD_URL/cache/npm/is-odd"
expect 403 "docker push into pkg/" -u "$PUSH_USER:$PUSH_TOKEN" -X POST "$DOCKYARD_URL/v2/pkg/x/blobs/uploads/"
