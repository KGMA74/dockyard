import { describe, expect, it } from 'vitest'
import { exampleNames, guideSteps, installSnippet, isPrerelease, libraryName, type Direction, type Tool } from './libraries'

const ctx = { url: 'https://registry.example.com', group: 'bf.kgmadev', scope: '@kgmadev' }

describe('libraryName', () => {
  it('reads the repositories the server creates', () => {
    expect(libraryName('pkg/maven/bf/kgmadev/thil-starter')).toBe('bf.kgmadev:thil-starter')
    expect(libraryName('pkg/npm/scoped/kgmadev/auth')).toBe('@kgmadev/auth')
    expect(libraryName('pkg/npm/plain/auth')).toBe('auth')
    expect(libraryName('pkg/pypi/my-lib')).toBe('my-lib')
    expect(libraryName('pkg/cargo/my_lib')).toBe('my_lib')
    expect(libraryName('pkg/composer/my-team/lib')).toBe('my-team/lib')
    expect(libraryName('pkg/go/github.com/team/lib/v2')).toBe('github.com/team/lib/v2')
    expect(libraryName('pkg/go/nodomain/lib')).toBeNull()
  })
  it('leaves images alone', () => {
    for (const repo of ['team/app', 'pkg/x', 'pkg/maven/x']) expect(libraryName(repo)).toBeNull()
  })
})

describe('guides', () => {
  it('put the registry address in every tool and direction', () => {
    for (const tool of ['gradle', 'maven', 'npm', 'pypi', 'cargo', 'composer', 'go'] as Tool[]) {
      for (const direction of ['publish', 'install'] as Direction[]) {
        const text = guideSteps(tool, direction, ctx).map(step => step.code).join('\n')
        // The CLI only wants the server's address.
        const path = direction === 'publish' && (tool === 'composer' || tool === 'go') ? '' : '/' + (tool === 'gradle' ? 'maven' : tool)
        expect(text, `${tool} ${direction}`).toContain('https://registry.example.com' + path)
      }
    }
  })
  it('write an .npmrc npm accepts', () => {
    expect(guideSteps('npm', 'publish', ctx)[1].code).toBe(
      '@kgmadev:registry=https://registry.example.com/npm/\n//registry.example.com/npm/:_auth=${DOCKYARD_NPM_AUTH}',
    )
  })
  it('never send pip to PyPI next to the private index', () => {
    const text = () => guideSteps('pypi', 'install', ctx).map(step => step.code).join('\n')
    expect(text()).not.toContain('extra-index-url')
    expect(text()).not.toContain('pypi.org')
    const steps = guideSteps('pypi', 'install', { ...ctx, cached: { maven: false, npm: false, pypi: true } })
    expect(steps[1].code).toContain('--extra-index-url https://registry.example.com/cache/pypi/simple/')
  })
  it('allow plain HTTP in Gradle only when the registry uses it', () => {
    const cached = { ...ctx, cached: { maven: true, npm: true, pypi: true } }
    expect(guideSteps('gradle', 'install', cached)[1].code).not.toContain('mavenCentral()')
    expect(guideSteps('gradle', 'install', cached)[1].code).toContain('/cache/maven")')
    expect(guideSteps('npm', 'install', cached)[1].code).toContain('/cache/npm/:_auth=')
    expect(guideSteps('npm', 'publish', cached)[1].code).not.toContain('/cache/')
    const code = (url: string) => guideSteps('gradle', 'install', { ...ctx, url })[1].code
    expect(code('https://r.example.com')).not.toContain('isAllowInsecureProtocol')
    expect(code('http://localhost:8080')).toContain('isAllowInsecureProtocol = true')
  })
})

it('isPrerelease reads each ecosystem\'s versions', () => {
  expect(['1.0rc1', '1.0a2', '1.0.dev3', '1.0', '1.0.post1'].map(v => isPrerelease('pypi', v))).toEqual([true, true, true, false, false])
  expect(['1.0.0-rc.1', '1.0.0'].map(v => isPrerelease('cargo', v))).toEqual([true, false])
})

it('installSnippet pins the version', () => {
  expect(installSnippet('gradle', 'bf.kgmadev:lib', '1.0.0')).toBe('implementation("bf.kgmadev:lib:1.0.0")')
  expect(installSnippet('pnpm', '@kgmadev/auth', '1.0.0')).toBe('pnpm add @kgmadev/auth@1.0.0')
  expect(installSnippet('maven', 'bf.kgmadev:lib', '1.0.0')).toContain('<artifactId>lib</artifactId>')
})

it('exampleNames prefers what exists, then what the account may use', () => {
  expect(exampleNames(['bf.kgmadev:lib'], [])).toEqual({ group: 'bf.kgmadev', scope: '@my-team' })
  expect(exampleNames([], ['pkg/maven/bf/kgmadev/*', 'pkg/npm/scoped/kgmadev/*'])).toEqual({
    group: 'bf.kgmadev',
    scope: '@kgmadev',
  })
  expect(exampleNames([], ['team-a/*'])).toEqual({ group: 'com.example', scope: '@my-team' })
})
