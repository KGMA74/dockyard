# Librairies : Maven, npm, Python, Rust, PHP et Go

**[🇬🇧 English version](./LIBRARIES.md)**

Dockyard peut héberger vos librairies privées Java, Kotlin, JavaScript, TypeScript, Python, Rust, PHP et Go à côté de vos images Docker. Vous publiez avec l'outil habituel, et les projets les installent comme n'importe quelle dépendance.

- [Activer](#activer)
- [Créer les comptes](#créer-les-comptes)
- [Gradle](#gradle) · [Maven](#maven) · [npm](#npm-pnpm-yarn) · [Python](#python) · [Cargo](#cargo) · [Composer](#composer) · [Go](#go) · [GitHub Actions](#github-actions)
- [Mettre en cache les registres publics](#mettre-en-cache-les-registres-publics)
- [Les règles à connaître](#les-règles-à-connaître)
- [Quand ça ne marche pas](#quand-ça-ne-marche-pas)
- [Exploitation](#exploitation)

La page *Librairies* de la console montre les mêmes fichiers, avec votre adresse et vos noms déjà remplis.

## Activer

```env
PACKAGES_ENABLED=true
PACKAGES_PUBLIC_URL=https://registry.example.com   # l'adresse vue par les outils de build, sans chemin
PACKAGES_MAX_UPLOAD_MB=100
```

Avec Helm : `libraries.enabled=true` et `libraries.publicURL`. Il faut `REGISTRY_MODE=embedded`.

Les noms d'image commençant par `pkg/` deviennent réservés : vérifiez d'abord que vous n'en avez pas.

## Créer les comptes

Dans la console, *Accès → Nouveau compte robot*. Deux suffisent pour commencer :

| Robot | Rôle | Dépôts |
|---|---|---|
| `ci-librairies` | Pusher | `pkg/maven/com/example/*`, `pkg/npm/scoped/mon-equipe/*`, `pkg/pypi/mon-equipe-*`, `pkg/cargo/mon-equipe-*`, `pkg/composer/mon-equipe/*`, `pkg/go/github.com/mon-equipe/*` |
| `lecture-librairies` | Reader | `pkg/*` |

Le nom d'utilisateur est `robot+ci-librairies` ; le secret n'est affiché qu'une fois. Sur votre poste, votre nom d'utilisateur avec votre mot de passe ou votre secret CLI marche aussi.

Les motifs utilisent le nom interne des librairies :

| Librairie | Dépôt |
|---|---|
| Maven `com.example:auth` | `pkg/maven/com/example/auth` |
| npm `@mon-equipe/auth` | `pkg/npm/scoped/mon-equipe/auth` |
| npm `auth` | `pkg/npm/plain/auth` |
| Python `my-lib` | `pkg/pypi/my-lib` |
| Rust `my-lib` | `pkg/cargo/my-lib` |
| PHP `my-team/my-lib` | `pkg/composer/my-team/my-lib` |
| Go `github.com/My-Team/my-lib` | `pkg/go/github.com/my-team/my-lib` (en minuscules) |

Tous les exemples lisent les identifiants dans l'environnement :

```bash
export DOCKYARD_USER='robot+ci-librairies'
export DOCKYARD_TOKEN='<secret>'
```

## Gradle

**Publier**, dans `build.gradle.kts`, puis `./gradlew publish` :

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

**Installer :**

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

`exclusiveContent` a son importance : `com.example` n'est alors cherché que dans Dockyard. Personne ne peut publier ailleurs une librairie du même nom et la faire entrer dans votre build, et Dockyard ne reçoit pas les noms de vos autres dépendances.

## Maven

Commitez `.mvn/settings.xml`, il ne contient aucun secret :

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

**Publier**, dans `pom.xml`, puis `mvn deploy -s .mvn/settings.xml` :

```xml
<distributionManagement>
  <repository>
    <id>dockyard</id>
    <url>https://registry.example.com/maven</url>
  </repository>
</distributionManagement>
```

**Installer**, dans `pom.xml`, puis construire avec le même `-s .mvn/settings.xml` :

```xml
<repositories>
  <repository>
    <id>dockyard</id>
    <url>https://registry.example.com/maven</url>
  </repository>
</repositories>
```

## npm, pnpm, Yarn

Dans le `.npmrc` du projet, qui ne contient pas de secret non plus :

```ini
@mon-equipe:registry=https://registry.example.com/npm/
//registry.example.com/npm/:_auth=${DOCKYARD_NPM_AUTH}
```

npm veut les identifiants réunis et encodés :

```bash
export DOCKYARD_NPM_AUTH=$(printf '%s:%s' "$DOCKYARD_USER" "$DOCKYARD_TOKEN" | base64 -w0)

npm publish                       # publier
npm publish --tag beta            # publier sans déplacer « latest »
npm install @mon-equipe/auth      # installer
npm dist-tag add @mon-equipe/auth@1.1.0 latest
```

Seul le scope `@mon-equipe` passe par Dockyard ; le reste vient toujours de npmjs. Préférez un nom avec scope : c'est lui qui permet cette séparation. pnpm lit le même `.npmrc`, Yarn 1 aussi ; Yarn 2 et suivants ont leur propre `.yarnrc.yml`.

## Python

**Publier** avec twine :

```bash
export TWINE_REPOSITORY_URL=https://registry.example.com/pypi/
export TWINE_USERNAME="$DOCKYARD_USER"
export TWINE_PASSWORD="$DOCKYARD_TOKEN"

python -m build && twine upload dist/*
```

ou avec uv :

```bash
UV_PUBLISH_URL=https://registry.example.com/pypi/ \
UV_PUBLISH_USERNAME="$DOCKYARD_USER" UV_PUBLISH_PASSWORD="$DOCKYARD_TOKEN" uv publish
```

**Installer.** Mettez les identifiants dans `~/.netrc`, que pip et uv lisent tous les deux, et gardez ce fichier hors du projet :

```
machine registry.example.com
login robot+read-libraries
password <secret>
```

Avec **pip**, dans `requirements.txt` :

```
--index-url https://registry.example.com/pypi/simple/
--extra-index-url https://registry.example.com/cache/pypi/simple/

my-lib==1.0.0
```

La deuxième adresse est le [cache de PyPI](#mettre-en-cache-les-registres-publics), et elle compte : entre plusieurs index, pip prend la version la plus haute. Avec `https://pypi.org/simple/` à sa place, quiconque y publie un `my-lib` plus récent entre dans vos builds. Le cache refuse tous les noms publiés ici. Si vous ne l'activez pas, gardez `--index-url` seul, pour des projets qui n'utilisent que des paquets privés.

Avec **uv**, dans `pyproject.toml` :

```toml
[[tool.uv.index]]
name = "dockyard"
url = "https://registry.example.com/pypi/simple/"

[[tool.uv.index]]
name = "public"
url = "https://registry.example.com/cache/pypi/simple/"
default = true
```

uv s'arrête au premier index qui connaît un paquet. Sans le cache, retirez le deuxième bloc : uv va alors chercher sur PyPI ce qui n'est pas ici.

Python ignore la casse et les séparateurs dans les noms : `My_Lib`, `my.lib` et `my-lib` sont un seul paquet, rangé sous `my-lib`. Les versions doivent être sous leur forme normalisée (`1.0.0rc1`, pas `1.0.0-rc1`), celle que les outils de build produisent d'eux-mêmes.

## Cargo

Commitez `.cargo/config.toml`, il ne contient aucun secret :

```toml
[registries.dockyard]
index = "sparse+https://registry.example.com/cargo/index/"
credential-provider = "cargo:token"
```

Cargo veut les identifiants réunis et encodés, après le mot `Basic` :

```bash
export CARGO_REGISTRIES_DOCKYARD_TOKEN="Basic $(printf '%s:%s' "$DOCKYARD_USER" "$DOCKYARD_TOKEN" | base64 -w0)"

cargo publish --registry dockyard                # publier
cargo add my-lib --registry dockyard             # installer
cargo search --registry dockyard my               # chercher parmi ceux que vous pouvez lire
cargo yank --registry dockyard my-lib@1.0.0      # retirer : les nouveaux projets ne l'ont plus
```

crates.io reste le registre par défaut, et seuls les crates marqués `registry = "dockyard"` viennent d'ici. Un crate qui dépend de crates publics n'a besoin de rien de plus. Les noms de crates doivent être en minuscules.

Une version retirée reste téléchargeable par les projets qui l'ont déjà dans leur lockfile. `cargo yank --undo` la remet, et le rôle pusher suffit pour les deux.

## Composer

Ceci couvre les packages Laravel, qui sont des packages Composer ordinaires. Composer n'a pas de commande pour publier, donc [`dockyard-cli`](https://github.com/KGMA74/dockyard/releases/latest) s'en charge. Depuis le dossier du package :

```bash
export DOCKYARD_SERVER=https://registry.example.com

git tag v1.0.0
dockyard-cli libraries publish .                   # la version est le tag du commit
dockyard-cli libraries publish . --version 1.0.0   # ou donnez-la
```

C'est le dernier commit qui est publié, jamais un fichier absent de git. Comme avec Packagist, `export-ignore` dans `.gitattributes` écarte des fichiers. N'écrivez pas la version dans `composer.json`.

**Installer** :

```bash
composer config --global http-basic.registry.example.com "$DOCKYARD_USER" "$DOCKYARD_TOKEN"
composer config repositories.dockyard composer https://registry.example.com/composer
composer require my-team/my-lib
```

La première ligne écrit dans votre compte, la deuxième dans `composer.json`, à commiter. Composer prend un package dans le premier dépôt qui l'a, et celui-ci passe avant Packagist : un package public du même nom ne peut pas prendre sa place.

Les versions s'écrivent `1.2.0`, ou `1.2.0-rc.1` pour une préversion (`alpha`, `beta`, `rc`).

## Go

Go n'a pas non plus de commande pour publier. Depuis le dossier du module :

```bash
export DOCKYARD_SERVER=https://registry.example.com

git tag v1.0.0
dockyard-cli libraries publish .                   # la version est le tag du commit
dockyard-cli libraries publish . --version v1.0.0  # ou donnez-la
```

Ici aussi, c'est le dernier commit qui est publié, sans `vendor/` ni les modules imbriqués. Le résultat est celui que Go construirait depuis git : `go.sum` reste le même, que le module vienne d'ici ou de son dépôt.

**Installer** : les identifiants vont dans `~/.netrc`, sous la forme `machine registry.example.com`, `login` et `password` (voir [Python](#python)). Si l'adresse a un port, écrivez-le aussi. Puis :

```bash
go env -w GOPROXY=https://registry.example.com/go,https://proxy.golang.org,direct
go env -w GONOSUMDB='github.com/my-team/*'

go get github.com/my-team/my-lib@latest
```

- **`GONOSUMDB`** garde vos modules hors de la base publique de sommes de contrôle, qui ne peut pas les connaître.
- **`GOPRIVATE` ne doit pas les couvrir** : il dit à Go d'éviter tous les proxys, celui-ci compris. S'il vous le faut, ajoutez `go env -w GONOPROXY=none`.
- **HTTPS est obligatoire** : Go n'envoie pas d'identifiants en HTTP simple.
- À partir de la v2, le chemin du module finit par `/v2`, comme Go le demande.

## GitHub Actions

Enregistrez `DOCKYARD_USER` et `DOCKYARD_TOKEN` dans les secrets du dépôt, puis publiez à chaque tag de version :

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
      - uses: KGMA74/dockyard/.github/actions/publish@main   # à épingler sur un commit
        with:
          format: gradle        # ou maven, npm, pypi, cargo, composer, go
          username: ${{ secrets.DOCKYARD_USER }}
          token: ${{ secrets.DOCKYARD_TOKEN }}
```

### Sans secret

Créez le robot avec *Connexion : GitHub Actions, sans secret* et indiquez votre dépôt GitHub. GitHub signe alors un jeton à chaque exécution : rien à stocker, rien à renouveler.

```yaml
    permissions: { contents: read, id-token: write }
    steps:
      # …
      - uses: KGMA74/dockyard/.github/actions/publish@main
        with:
          format: gradle
          username: robot+ci-libraries
          audience: https://registry.example.com   # comme sur le robot
```

Limitez-le à `refs/tags/v*` si seuls les tags de version doivent publier. Un agent ou un service qui a un compte chez Thil Gate, ou chez tout fournisseur OpenID Connect, fait de même : son jeton d'accès sert de mot de passe au robot. Le jeton doit contenir l'audience du robot : dans Keycloak, ajoutez un mapper *audience* au client.

| Entrée | |
|---|---|
| `format` | `gradle`, `maven`, `npm`, `pypi`, `cargo`, `composer` ou `go` |
| `username`, `token` | Le compte robot, et son secret s'il en a un |
| `audience` | Sans `token`, l'audience indiquée sur le robot |
| `url` | L'adresse du registre, pour `pypi`, `composer` et `go` : les autres outils la lisent dans le projet |
| `version` | Pour `composer` et `go`. Par défaut, le tag git |
| `path` | Dossier du projet, `.` par défaut |
| `npm-tag` | dist-tag npm ; par défaut `latest`, ou `next` pour une pré-version |

Pour Maven, l'action fournit le `settings.xml` quand le projet n'en a pas ; l'`<id>` du dépôt doit alors être `dockyard`. Pour Python, elle envoie ce qui est dans `dist/`, ou le construit d'abord. Pour Cargo, le registre doit s'appeler `dockyard` dans `.cargo/config.toml`. Pour PHP et Go, elle télécharge `dockyard-cli` et le vérifie.

## Mettre en cache les registres publics

```env
PACKAGES_MAVEN_UPSTREAM=https://repo.maven.apache.org/maven2
PACKAGES_NPM_UPSTREAM=https://registry.npmjs.org
PACKAGES_PYPI_UPSTREAM=https://pypi.org
```

Dockyard sert alors aussi les librairies publiques, depuis un cache sur son volume. Les builds vont plus vite, et ce qui a déjà été téléchargé reste disponible quand le registre public tombe. Utilisez ces adresses à la place des adresses publiques :

```kotlin
repositories {
    maven {
        url = uri("https://registry.example.com/cache/maven")   // à la place de mavenCentral()
        credentials { username = System.getenv("DOCKYARD_USER"); password = System.getenv("DOCKYARD_TOKEN") }
    }
}
```

```ini
# .npmrc
registry=https://registry.example.com/cache/npm/
//registry.example.com/cache/npm/:_auth=${DOCKYARD_NPM_AUTH}
```

Pour Python, voir [plus haut](#python).

Les librairies publiques et privées gardent volontairement des adresses séparées : quelqu'un qui publie un paquet public sous le nom d'une de vos librairies ne peut pas le faire entrer dans vos builds. Le cache refuse aussi toute librairie, et tout scope npm, publiés ici. N'importe quel compte peut le lire.

Les plugins Gradle viennent de leur propre portail, qui n'est pas mis en cache. `npm audit` n'est pas relayé. crates.io n'est pas mis en cache : Cargo sépare de lui-même les deux registres. Packagist et les modules Go non plus : Composer et Go cherchent d'eux-mêmes ici d'abord.

## Scanner les dépendances

Avec `SCAN_ENABLED=true`, un administrateur peut scanner une version depuis la page de la librairie, et le *scan au push* de la page *Sécurité* couvre les nouvelles versions. Les résultats rejoignent ceux des images sur la page *Vulnérabilités*.

- **Maven, Gradle** : les dépendances déclarées dans le POM et celles qu'elles entraînent. Trivy lit leurs POM sur Maven Central ; avec `TRIVY_OFFLINE=true`, seules celles qui sont déclarées sont vérifiées. C'est aussi le cas, et le scan est marqué *Partiel*, quand Maven Central limite les requêtes.
- **npm** : la version la plus basse que chaque plage de `package.json` accepte. `^4.17.0` est signalé si 4.17.0 est vulnérable, car le paquet permet de la garder : relevez la plage.
- **Python, Cargo** : pareil, à partir des dépendances déclarées. Les extras, et les crates qui ne servent qu'aux tests, sont laissés de côté.
- **Composer** : pareil, sans `require-dev`.
- **Go** : les versions exactes de `go.mod`, y compris les indirectes.

Le code de la librairie elle-même n'est pas analysé, et une librairie vulnérable n'est jamais bloquée. La règle qui bloque les pulls vaut pour les images.

## Les règles à connaître

- **Une version publiée ne change jamais.** Renvoyer les mêmes fichiers passe, donc un job échoué peut être relancé. Un contenu différent est refusé avec `409` : publiez une nouvelle version.
- **Un jar reconstruit est rarement identique**, car il contient des dates. Pour relancer une publication depuis un nouveau build, rendez les archives reproductibles dans Gradle :
  ```kotlin
  tasks.withType<AbstractArchiveTask>().configureEach {
      isPreserveFileTimestamps = false
      isReproducibleFileOrder = true
  }
  ```
- **Un wheel ou une archive source reconstruits plus tard** peuvent aussi différer : renvoyez les fichiers du premier build, ou publiez une nouvelle version. Cargo refuse de lui-même d'envoyer deux fois une version.
- **`-SNAPSHOT` n'est pas pris en charge.** Publiez `1.0.0-rc.1`.
- **La lecture demande toujours un compte**, même quand les images sont ouvertes au pull anonyme.
- **`+` est interdit dans une version**, et un nom ne peut pas contenir les segments `tags` ou `manifests`.
- **La rétention et la réplication ignorent les librairies.** Seul un administrateur supprime une version, depuis la console.

## Quand ça ne marche pas

| Vous voyez | Cause |
|---|---|
| `401` | Identifiants faux ou expirés, ou variables d'environnement absentes |
| `403` | Les motifs du robot ne couvrent pas cette librairie, ou c'est un reader. Le message nomme le dépôt |
| `404` à l'installation | Pas publiée, ou groupe ou scope mal écrit |
| `409` | Cette version existe avec un autre contenu |
| `413` | Fichier plus gros que `PACKAGES_MAX_UPLOAD_MB`, ou que ce que votre proxy accepte |
| `507` | Quota atteint |
| Gradle refuse l'adresse | Le registre est servi en HTTP simple : passez en HTTPS, ou `isAllowInsecureProtocol = true` pour un essai local |
| pip ignore l'adresse | Le registre est servi en HTTP simple : passez en HTTPS, ou `--trusted-host` pour un essai local |
| pip ne trouve pas une dépendance publique | Seul l'index privé est configuré : activez le cache et ajoutez son adresse |
| Go répond 401 | L'adresse est en HTTP, ou le port manque dans `~/.netrc` |
| Go va sur GitHub au lieu de venir ici | `GOPRIVATE` couvre le module : voir [Go](#go) |
| npm, pip ou Cargo télécharge depuis la mauvaise adresse | `PACKAGES_PUBLIC_URL` n'est pas l'adresse vue par les clients |

## Exploitation

- **Stockage.** Une version est un manifeste OCI dans `pkg/…`, dont les couches sont les fichiers. Le garbage collection, le bucket S3 et les quotas habituels s'appliquent.
- **Index.** SQLite garde une copie des noms et des sommes de contrôle. Après avoir restauré les fichiers sans leur base, reconstruisez-le avec `dockyard-cli libraries reindex`.
- **Événements.** Les webhooks peuvent s'abonner à `package`, envoyé à l'arrivée du premier fichier d'une version. Les publications figurent aussi dans le journal d'audit.
