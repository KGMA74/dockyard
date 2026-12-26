// Everything the console knows about library names and build tool snippets.
// Pure functions: the guides, the library page and their tests share them.

export type LibraryFormat = 'maven' | 'npm' | 'pypi' | 'cargo' | 'composer' | 'go'
export const FORMATS: LibraryFormat[] = ['maven', 'npm', 'pypi', 'cargo', 'composer', 'go']

/** What people call the library stored in `repo`; null for an image.
 *  Mirrors reference.PackageFromRepo on the server. */
export function libraryName(repo: string): string | null {
  const [root, format, ...rest] = repo.split('/')
  if (root !== 'pkg') return null
  if ((format === 'pypi' || format === 'cargo') && rest.length === 1 && rest[0]) return rest[0]
  if (format === 'go' && rest[0]?.includes('.')) return rest.join('/') // in lowercase: the list has the exact path
  if (rest.length < 2) return null
  if (format === 'composer' && rest.length === 2) return rest.join('/')
  if (format === 'maven') return `${rest.slice(0, -1).join('.')}:${rest[rest.length - 1]}`
  if (format === 'npm' && rest[0] === 'plain' && rest.length === 2) return rest[1]
  if (format === 'npm' && rest[0] === 'scoped' && rest.length === 3) return `@${rest[1]}/${rest[2]}`
  return null
}

/** The ecosystem of the library stored in `repo`; null for an image. Two
 *  formats can share a name (flowpay in Rust and in Python): the views
 *  that mix them show it. */
export function libraryFormat(repo: string): LibraryFormat | null {
  if (libraryName(repo) === null) return null
  return repo.split('/')[1] as LibraryFormat
}

/** A repository as people know it: libraries by their own name. */
export function repoLabel(repo: string): string {
  return libraryName(repo) ?? repo
}

/** Whether a version is a pre-release, which nobody gets without asking. */
export function isPrerelease(format: LibraryFormat, version: string): boolean {
  return format === 'pypi' ? /\d(a|b|rc)\d|\.dev\d/.test(version) : version.includes('-')
}

export type Tool = 'gradle' | 'maven' | 'npm' | 'pypi' | 'cargo' | 'composer' | 'go' | 'actions'
export type Direction = 'publish' | 'install'

/** One step of a guide: `id` names its sentence in the translations. */
export interface Step {
  id: 'credentials' | 'npmCredentials' | 'pypiCredentials' | 'pipCredentials' | 'cargoCredentials' | 'cargoRegistry' | 'cliCredentials' | 'cliPublish' | 'composerRepository' | 'composerAuth' | 'netrc' | 'goProxy' | 'pipNoCache' | 'uv' | 'configure' | 'settings' | 'run' | 'dependency' | 'secrets' | 'workflow'
  file?: string
  code: string
  /** A command to run, as opposed to a file to edit. */
  shell?: boolean
}

export interface GuideContext {
  /** Address build tools use, no trailing slash (PACKAGES_PUBLIC_URL). */
  url: string
  /** Maven group and npm scope to show, e.g. "bf.kgmadev" and "@kgmadev". */
  group: string
  scope: string
  /** Public registries this server caches: guides then go through it. */
  cached?: { maven: boolean; npm: boolean; pypi: boolean }
}

const EXPORTS = `export DOCKYARD_USER='robot+<name>'
export DOCKYARD_TOKEN='<secret>'`

const NPM_AUTH = `${EXPORTS}
export DOCKYARD_NPM_AUTH=$(printf '%s:%s' "$DOCKYARD_USER" "$DOCKYARD_TOKEN" | base64 -w0)`

const CARGO_AUTH = `${EXPORTS}
export CARGO_REGISTRIES_DOCKYARD_TOKEN="Basic $(printf '%s:%s' "$DOCKYARD_USER" "$DOCKYARD_TOKEN" | base64 -w0)"`

/** "https://host:port" → "host:port", what a .netrc wants without the port. */
function hostname(url: string): string {
  return new URL(url).hostname
}

const MAVEN_SETTINGS = `<settings>
  <servers>
    <server>
      <id>dockyard</id>
      <username>\${env.DOCKYARD_USER}</username>
      <password>\${env.DOCKYARD_TOKEN}</password>
    </server>
  </servers>
</settings>`

/** PHP and Go have no publish command: the CLI sends the commit. */
function publishSource(url: string): Step[] {
  return [
    { id: 'cliCredentials', code: `export DOCKYARD_SERVER=${url}\n${EXPORTS}`, shell: true },
    { id: 'cliPublish', code: 'git tag v1.0.0\ndockyard-cli libraries publish .', shell: true },
  ]
}

/** Gradle refuses plain HTTP unless told otherwise. */
function insecure(url: string, indent: string): string {
  return url.startsWith('http://') ? `\n${indent}isAllowInsecureProtocol = true` : ''
}

function gradleRepository(url: string, indent: string, path = 'maven'): string {
  return [
    `maven {`,
    `    url = uri("${url}/${path}")${insecure(url, `${indent}    `)}`,
    `    credentials {`,
    `        username = System.getenv("DOCKYARD_USER")`,
    `        password = System.getenv("DOCKYARD_TOKEN")`,
    `    }`,
    `}`,
  ].join(`\n${indent}`)
}

function npmrc({ url, scope, cached }: GuideContext): string {
  const host = url.replace(/^https?:/, '')
  const publicLibraries = cached?.npm ? `registry=${url}/cache/npm/
${host}/cache/npm/:_auth=\${DOCKYARD_NPM_AUTH}
` : ''
  return `${publicLibraries}${scope}:registry=${url}/npm/
${host}/npm/:_auth=\${DOCKYARD_NPM_AUTH}`
}

/** pip takes the highest version among all its indexes. Without the cache,
 *  which refuses names published here, only one index is safe. */
function pipIndexes({ url, cached }: GuideContext): string {
  return cached?.pypi
    ? `--index-url ${url}/pypi/simple/
--extra-index-url ${url}/cache/pypi/simple/`
    : `--index-url ${url}/pypi/simple/`
}

/** uv stops at the first index that has a package: ours comes first. */
function uvIndexes({ url, cached }: GuideContext): string {
  return `[[tool.uv.index]]
name = "dockyard"
url = "${url}/pypi/simple/"${
    cached?.pypi
      ? `

[[tool.uv.index]]
name = "public"
url = "${url}/cache/pypi/simple/"
default = true`
      : ''
  }`
}

export function guideSteps(tool: Tool, direction: Direction, ctx: GuideContext): Step[] {
  const { url, group, scope } = ctx
  const credentials: Step = { id: 'credentials', code: EXPORTS, shell: true }
  const npmSetup: Step[] = [
    { id: 'npmCredentials', code: NPM_AUTH, shell: true },
    { id: 'configure', file: '.npmrc', code: npmrc(direction === 'install' ? ctx : { ...ctx, cached: undefined }) },
  ]
  switch (tool) {
    case 'gradle':
      return direction === 'publish'
        ? [
            credentials,
            {
              id: 'configure',
              file: 'build.gradle.kts',
              code: `plugins {
    \`java-library\`
    \`maven-publish\`
}

group = "${group}"
version = "1.0.0"

publishing {
    publications { create<MavenPublication>("lib") { from(components["java"]) } }
    repositories {
        ${gradleRepository(url, '        ')}
    }
}`,
            },
            { id: 'run', code: './gradlew publish', shell: true },
          ]
        : [
            credentials,
            {
              id: 'dependency',
              file: 'build.gradle.kts',
              code: `repositories {
    ${ctx.cached?.maven ? gradleRepository(url, '    ', 'cache/maven') : 'mavenCentral()'}
    exclusiveContent {
        forRepository {
            ${gradleRepository(url, '            ')}
        }
        filter { includeGroup("${group}") }
    }
}

dependencies {
    implementation("${group}:my-library:1.0.0")
}`,
            },
          ]
    case 'maven':
      return [
        credentials,
        { id: 'settings', file: '.mvn/settings.xml', code: MAVEN_SETTINGS },
        direction === 'publish'
          ? {
              id: 'configure',
              file: 'pom.xml',
              code: `<distributionManagement>
  <repository>
    <id>dockyard</id>
    <url>${url}/maven</url>
  </repository>
</distributionManagement>`,
            }
          : {
              id: 'dependency',
              file: 'pom.xml',
              code: `<repositories>
  <repository>
    <id>dockyard</id>
    <url>${url}/maven</url>
  </repository>
</repositories>

<dependency>
  <groupId>${group}</groupId>
  <artifactId>my-library</artifactId>
  <version>1.0.0</version>
</dependency>`,
            },
        {
          id: 'run',
          code: direction === 'publish' ? 'mvn deploy -s .mvn/settings.xml' : 'mvn package -s .mvn/settings.xml',
          shell: true,
        },
      ]
    case 'npm':
      return [
        ...npmSetup,
        { id: 'run', code: direction === 'publish' ? 'npm publish' : `npm install ${scope}/my-library`, shell: true },
      ]
    case 'pypi':
      return direction === 'publish'
        ? [
            {
              id: 'pypiCredentials',
              code: `export TWINE_REPOSITORY_URL=${url}/pypi/
export TWINE_USERNAME='robot+<name>'
export TWINE_PASSWORD='<secret>'`,
              shell: true,
            },
            { id: 'run', code: 'python -m build && twine upload dist/*', shell: true },
          ]
        : [
            {
              id: 'pipCredentials',
              file: '~/.netrc',
              code: `machine ${hostname(url)}
login robot+<name>
password <secret>`,
            },
            { id: ctx.cached?.pypi ? 'configure' : 'pipNoCache', file: 'requirements.txt', code: pipIndexes(ctx) + '\n\nmy-library==1.0.0' },
            { id: 'run', code: 'pip install -r requirements.txt', shell: true },
            { id: 'uv', file: 'pyproject.toml', code: uvIndexes(ctx) },
          ]
    case 'cargo':
      return [
        { id: 'cargoCredentials', code: CARGO_AUTH, shell: true },
        {
          id: 'cargoRegistry',
          file: '.cargo/config.toml',
          code: `[registries.dockyard]
index = "sparse+${url}/cargo/index/"
credential-provider = "cargo:token"`,
        },
        {
          id: 'run',
          code: direction === 'publish' ? 'cargo publish --registry dockyard' : 'cargo add my-library --registry dockyard',
          shell: true,
        },
      ]
    case 'composer':
      return direction === 'publish'
        ? publishSource(url)
        : [
            {
              id: 'composerAuth',
              code: `composer config --global http-basic.${new URL(url).host} 'robot+<name>' '<secret>'`,
              shell: true,
            },
            {
              id: 'composerRepository',
              code: `composer config repositories.dockyard composer ${url}/composer${url.startsWith('http://') ? '\ncomposer config secure-http false' : ''}`,
              shell: true,
            },
            { id: 'run', code: 'composer require my-team/my-library', shell: true },
          ]
    case 'go':
      return direction === 'publish'
        ? publishSource(url)
        : [
            { id: 'netrc', file: '~/.netrc', code: `machine ${new URL(url).host}\nlogin robot+<name>\npassword <secret>` },
            {
              id: 'goProxy',
              code: `go env -w GOPROXY=${url}/go,https://proxy.golang.org,direct\ngo env -w GONOSUMDB='example.com/*'`,
              shell: true,
            },
            { id: 'run', code: 'go get example.com/my-library@latest', shell: true },
          ]
    case 'actions':
      return direction === 'publish'
        ? [
            { id: 'secrets', code: 'DOCKYARD_USER\nDOCKYARD_TOKEN' },
            {
              id: 'workflow',
              file: '.github/workflows/publish.yml',
              code: `on:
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
      - uses: KGMA74/dockyard/.github/actions/publish@main
        with:
          format: gradle   # or maven, npm, pypi, cargo, composer, go
          username: \${{ secrets.DOCKYARD_USER }}
          token: \${{ secrets.DOCKYARD_TOKEN }}`,
            },
          ]
        : [
            { id: 'secrets', code: 'DOCKYARD_USER\nDOCKYARD_TOKEN' },
            {
              id: 'workflow',
              file: '.github/workflows/build.yml',
              code: `- run: ./gradlew build
  env:
    DOCKYARD_USER: \${{ secrets.DOCKYARD_USER }}
    DOCKYARD_TOKEN: \${{ secrets.DOCKYARD_TOKEN }}`,
            },
          ]
  }
}

export type InstallTool = 'gradle' | 'maven' | 'npm' | 'pnpm' | 'yarn' | 'pip' | 'uv' | 'cargo' | 'composer' | 'go'

export function installTools(format: LibraryFormat): InstallTool[] {
  switch (format) {
    case 'maven':
      return ['gradle', 'maven']
    case 'npm':
      return ['npm', 'pnpm', 'yarn']
    case 'pypi':
      return ['pip', 'uv']
    case 'cargo':
      return ['cargo']
    case 'composer':
      return ['composer']
    case 'go':
      return ['go']
  }
}

/** The line that adds one exact version to a project. */
export function installSnippet(tool: InstallTool, name: string, version: string): string {
  if (tool === 'gradle') return `implementation("${name}:${version}")`
  if (tool === 'maven') {
    const [group, artifact] = name.split(':')
    return `<dependency>
  <groupId>${group}</groupId>
  <artifactId>${artifact}</artifactId>
  <version>${version}</version>
</dependency>`
  }
  if (tool === 'pip') return `${name}==${version}`
  if (tool === 'uv') return `uv add ${name}==${version}`
  if (tool === 'cargo') return `cargo add ${name}@${version} --registry dockyard`
  if (tool === 'composer') return `composer require ${name}:${version}`
  if (tool === 'go') return `go get ${name}@${version}`
  return `${tool} ${tool === 'npm' ? 'install' : 'add'} ${name}@${version}`
}

/** Group and scope to use in examples: those of what is already published,
 *  else those the account is limited to, else neutral placeholders. */
export function exampleNames(names: string[], patterns: string[]): Pick<GuideContext, 'group' | 'scope'> {
  const fromPatterns = patterns
    .filter(pattern => /^pkg\/.+\/\*$/.test(pattern))
    .map(pattern => libraryName(pattern.replace('*', 'x')))
    .filter(name => name !== null)
  const all = [...names, ...fromPatterns]
  return {
    group: all.find(name => name.includes(':'))?.split(':')[0] ?? 'com.example',
    scope: all.find(name => name.startsWith('@'))?.split('/')[0] ?? '@my-team',
  }
}
