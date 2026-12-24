// Everything the console knows about library names and build tool snippets.
// Pure functions: the guides, the library page and their tests share them.

export type LibraryFormat = 'maven' | 'npm'

/** What people call the library stored in `repo`; null for an image.
 *  Mirrors reference.PackageFromRepo on the server. */
export function libraryName(repo: string): string | null {
  const [root, format, ...rest] = repo.split('/')
  if (root !== 'pkg' || rest.length < 2) return null
  if (format === 'maven') return `${rest.slice(0, -1).join('.')}:${rest[rest.length - 1]}`
  if (format === 'npm' && rest[0] === 'plain' && rest.length === 2) return rest[1]
  if (format === 'npm' && rest[0] === 'scoped' && rest.length === 3) return `@${rest[1]}/${rest[2]}`
  return null
}

/** A repository as people know it: libraries by their own name. */
export function repoLabel(repo: string): string {
  return libraryName(repo) ?? repo
}

export type Tool = 'gradle' | 'maven' | 'npm' | 'actions'
export type Direction = 'publish' | 'install'

/** One step of a guide: `id` names its sentence in the translations. */
export interface Step {
  id: 'credentials' | 'npmCredentials' | 'configure' | 'settings' | 'run' | 'dependency' | 'secrets' | 'workflow'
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
  cached?: { maven: boolean; npm: boolean }
}

const EXPORTS = `export DOCKYARD_USER='robot+<name>'
export DOCKYARD_TOKEN='<secret>'`

const NPM_AUTH = `${EXPORTS}
export DOCKYARD_NPM_AUTH=$(printf '%s:%s' "$DOCKYARD_USER" "$DOCKYARD_TOKEN" | base64 -w0)`

const MAVEN_SETTINGS = `<settings>
  <servers>
    <server>
      <id>dockyard</id>
      <username>\${env.DOCKYARD_USER}</username>
      <password>\${env.DOCKYARD_TOKEN}</password>
    </server>
  </servers>
</settings>`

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
          format: gradle   # or maven, npm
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

export type InstallTool = 'gradle' | 'maven' | 'npm' | 'pnpm' | 'yarn'

export function installTools(format: LibraryFormat): InstallTool[] {
  return format === 'maven' ? ['gradle', 'maven'] : ['npm', 'pnpm', 'yarn']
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
