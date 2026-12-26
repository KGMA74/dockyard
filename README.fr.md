<img src="./assets/brand/dockyard-app-icon.svg" alt="" width="64" height="64">

# Dockyard

[![CI](https://github.com/KGMA74/dockyard/actions/workflows/ci.yml/badge.svg)](https://github.com/KGMA74/dockyard/actions/workflows/ci.yml)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](./LICENSE)
[![Artifact Hub](https://img.shields.io/endpoint?url=https://artifacthub.io/badge/repository/dockyard)](https://artifacthub.io/packages/search?repo=dockyard)

**[🇬🇧 English version](./README.md)**

**Dockyard est un registre d'artefacts auto-hébergé.** Il range, protège et distribue ce que vos équipes construisent : images Docker et librairies Java, JavaScript, Python, PHP, Go et Rust.

Il couvre tout le parcours d'un artefact, du job de CI qui le publie au serveur qui le tire : qui peut publier et lire, et qui est prévenu. Le scan de vulnérabilités couvre les images et les dépendances des librairies. Les images ont en plus la vérification des signatures, la rétention et la réplication. Les mêmes comptes, le même stockage et la même console, dans un seul binaire Go, sans base de données à installer.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="./assets/screenshots/overview-fr-dark.png">
  <img src="./assets/screenshots/overview-fr-light.png" alt="Vue d'ensemble de la console Dockyard : nombre de dépôts, de tags et de blobs, stockage, images poussées récemment, dernières librairies, état du registre">
</picture>

## Ce qu'il fait

| | |
|---|---|
| **Images Docker** | L'API de registre OCI, vérifiée par sa suite de conformité officielle : `docker push` et `pull` qui reprennent après une coupure, multi-arch, comparaison de tags, contenu des couches, export et import |
| **Librairies** | Des dépôts Maven, npm, PyPI, Cargo, Composer et Go privés pour `gradle publish`, `mvn deploy`, `npm publish`, `twine upload`, `cargo publish` et `dockyard-cli`, avec les mêmes comptes et le même stockage que les images, et un cache de Maven Central, npmjs et PyPI. [Guide](./LIBRARIES.fr.md) |
| **Sécurité** | Scans Trivy des images et des dépendances des librairies, à la demande ou au push, rapports en PDF, CSV ou JSON, pull bloqué au-dessus d'une sévérité, signatures cosign exigées au push. Le conteneur ne tourne jamais en root, et [les releases sont signées](./SECURITY.md) |
| **Accès** | Trois rôles limités à des motifs de dépôts, comptes robots pour la CI et les agents, avec un secret qui expire ou sans secret (jetons GitHub Actions et Thil Gate), SSO avec Thil Gate ou tout fournisseur OpenID Connect, journal d'audit |
| **Entretien** | Règles de rétention, garbage collection, quotas, tags non modifiables, sauvegarde de la base sur S3 et nettoyage des scans périmés chaque nuit, avec un aperçu là où quelque chose peut être perdu |
| **Intégrations** | Webhooks (Slack, Discord, JSON signé), réplication vers d'autres registres, métriques Prometheus, traces OpenTelemetry |
| **Console** | En direct, en français et en anglais, claire ou sombre, avec des commandes et des fichiers à copier qui contiennent déjà l'adresse de votre registre |

Les fichiers vont sur le disque local ou dans un bucket compatible S3. Dockyard peut aussi se placer devant un registre existant, en `proxy` ou en cache (`mirror`).

### Nouveau : les librairies, maintenant aussi en Python, Rust, PHP et Go

Dockyard fait maintenant pour vos librairies privées ce pour quoi on installe Nexus, sans deuxième serveur. Une version publiée ne change jamais, la lecture demande toujours un compte, et une [GitHub Action](./LIBRARIES.fr.md#github-actions) publie depuis n'importe quel dépôt en une étape.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="./assets/screenshots/libraries-fr-dark.png">
  <img src="./assets/screenshots/libraries-fr-light.png" alt="Page Librairies : paquets Maven et npm avec leur dernière version, et un guide avec les fichiers à coller pour Gradle, Maven, npm ou GitHub Actions">
</picture>

## Architecture

![Architecture de Dockyard : Docker, Kubernetes, les outils de build, la CI et les personnes joignent un seul port ; le contrôle d'accès vérifie chaque requête ; le moteur sert les images et les librairies ; les fichiers vont sur disque ou S3, le reste dans SQLite ; les événements déclenchent scans, webhooks, réplicas et console](./assets/architecture.fr.svg)

- **Une règle pour toutes les entrées.** Le dépôt autorisé est calculé par le même code que le dépôt servi, pour `/v2`, `/maven`, `/npm`, `/pypi`, `/cargo`, `/composer` et `/go`.
- **Un seul format de stockage.** Une version de librairie est un manifeste OCI, comme une image. La déduplication, S3, les quotas et le garbage collection valent pour les deux.
- **Un seul réplica.** Les comptes, les scans, les politiques et le journal d'audit sont dans SQLite, sur le volume : Dockyard ne se met pas à l'échelle horizontalement.

## Démarrer

```bash
docker run -d --name dockyard -p 8080:8080 -v dockyard-data:/data \
  -e REGISTRY_STORAGE_PATH=/data \
  -e AUTH_USERNAME=admin -e AUTH_PASSWORD=changeme123 \
  -e JWT_SECRET="$(openssl rand -hex 32)" \
  ghcr.io/kgma74/dockyard:latest
```

Ouvrez `http://localhost:8080`, connectez-vous et changez le mot de passe. Sur Kubernetes :

```bash
helm upgrade --install dockyard oci://ghcr.io/kgma74/charts/dockyard \
  --namespace registry --create-namespace --set auth.password=changeme123
```

Le [README du chart](./helm/dockyard/README.md) liste ses valeurs, et [`terraform/`](./terraform/README.md) crée un bucket S3 et déploie le chart d'un coup.

### Pousser et tirer une image

```bash
docker login localhost:8080 -u admin
docker tag mon-image:latest localhost:8080/mon-equipe/mon-image:1.0.0
docker push localhost:8080/mon-equipe/mon-image:1.0.0

docker pull localhost:8080/mon-equipe/mon-image:1.0.0
```

Docker Desktop sur Windows et Mac : utilisez `host.docker.internal:8080` au lieu de `localhost:8080`, et ajoutez-le aux `insecure-registries` dans *Settings → Docker Engine*.

### Publier et installer une librairie

Activez la fonction avec `PACKAGES_ENABLED=true` et `PACKAGES_PUBLIC_URL=https://registry.example.com`, puis indiquez le registre à l'outil de build :

```bash
./gradlew publish      # ou : mvn deploy, npm publish, twine upload, cargo publish
```

```kotlin
dependencies { implementation("com.example:ma-librairie:1.0.0") }
```

Les fichiers complets pour Gradle, Maven, npm, Python, Cargo, Composer, Go et GitHub Actions sont dans **[LIBRARIES.fr.md](./LIBRARIES.fr.md)**, et dans la console avec votre adresse déjà remplie.

## Documentation

| | |
|---|---|
| [CONFIGURATION.md](./CONFIGURATION.md) | Tous les réglages, par thème (en anglais) |
| [LIBRARIES.fr.md](./LIBRARIES.fr.md) | Publier et installer des librairies Maven, npm, Python, Rust, PHP et Go |
| [API.md](./API.md) | API d'administration, API du registre, `dockyard-cli`, Makefile (en anglais) |
| [`api/openapi.yaml`](./api/openapi.yaml) | Le contrat de l'API d'administration (OpenAPI 3) |
| [Chart Helm](./helm/dockyard/README.md), [Terraform](./terraform/README.md) | Déploiement (en anglais) |

Mise à jour depuis la 0.10 ou avant : le conteneur ne tourne plus en root, voir le [changelog](./CHANGELOG.md#upgrading) (en anglais).

## Développer

Il faut Go 1.26+ et Node.js 22+.

```bash
cp .env.example .env
make run       # serveur sur :8080, lit .env
make ui-dev    # console avec rechargement à chaud sur :5173
make test lint
```

Pour proposer un changement, lisez [CONTRIBUTING.md](./CONTRIBUTING.md) (en anglais). `make release` construit la console et l'embarque dans le binaire.

## Licence

MIT, voir [LICENSE](./LICENSE).
