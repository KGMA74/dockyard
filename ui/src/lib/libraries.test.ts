import { describe, expect, it } from 'vitest'
import { exampleNames, guideSteps, installSnippet, libraryName, type Direction, type Tool } from './libraries'

const ctx = { url: 'https://registry.example.com', group: 'bf.kgmadev', scope: '@kgmadev' }

describe('libraryName', () => {
  it('reads the repositories the server creates', () => {
    expect(libraryName('pkg/maven/bf/kgmadev/thil-starter')).toBe('bf.kgmadev:thil-starter')
    expect(libraryName('pkg/npm/scoped/kgmadev/auth')).toBe('@kgmadev/auth')
    expect(libraryName('pkg/npm/plain/auth')).toBe('auth')
  })
  it('leaves images alone', () => {
    for (const repo of ['team/app', 'pkg/x', 'pkg/maven/x']) expect(libraryName(repo)).toBeNull()
  })
})

describe('guides', () => {
  it('put the registry address in every tool and direction', () => {
    for (const tool of ['gradle', 'maven', 'npm'] as Tool[]) {
      for (const direction of ['publish', 'install'] as Direction[]) {
        const text = guideSteps(tool, direction, ctx).map(step => step.code).join('\n')
        expect(text, `${tool} ${direction}`).toContain('registry.example.com/' + (tool === 'npm' ? 'npm' : 'maven'))
      }
    }
  })
  it('write an .npmrc npm accepts', () => {
    expect(guideSteps('npm', 'publish', ctx)[1].code).toBe(
      '@kgmadev:registry=https://registry.example.com/npm/\n//registry.example.com/npm/:_auth=${DOCKYARD_NPM_AUTH}',
    )
  })
  it('allow plain HTTP in Gradle only when the registry uses it', () => {
    const cached = { ...ctx, cached: { maven: true, npm: true } }
    expect(guideSteps('gradle', 'install', cached)[1].code).not.toContain('mavenCentral()')
    expect(guideSteps('gradle', 'install', cached)[1].code).toContain('/cache/maven")')
    expect(guideSteps('npm', 'install', cached)[1].code).toContain('/cache/npm/:_auth=')
    expect(guideSteps('npm', 'publish', cached)[1].code).not.toContain('/cache/')
    const code = (url: string) => guideSteps('gradle', 'install', { ...ctx, url })[1].code
    expect(code('https://r.example.com')).not.toContain('isAllowInsecureProtocol')
    expect(code('http://localhost:8080')).toContain('isAllowInsecureProtocol = true')
  })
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
