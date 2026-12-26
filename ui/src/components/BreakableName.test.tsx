import { render } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import { BreakableName } from './kit'

describe('BreakableName', () => {
  it.each([
    ['flowpay/api:1.4.1', 'flowpay/|api:|1.4.1'],
    ['bf.kgmadev:thil-spring-boot-starter', 'bf.|kgmadev:|thil-|spring-|boot-|starter'],
    ['@kgmadev/ui-kit', '@kgmadev/|ui-|kit'],
    ['1.0.0-rc.1', '1.0.0-|rc.1'],
    ['a//b..c', 'a//|b..|c'],
  ])('%s', (name, want) => {
    const { container } = render(<BreakableName>{name}</BreakableName>)
    expect(container.textContent).toBe(name)
    expect(container.innerHTML.replace(/<wbr>/g, '|')).toBe(want)
  })
})
