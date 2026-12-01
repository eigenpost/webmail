/** The address-pattern vectors the server's matcher runs too, so both sides refuse the same people. */
import { describe, expect, it } from 'vitest'
import { patternMatches, refusingList } from '@/patterns'

describe('patternMatches', () => {
  it.each([
    ['example.com', 'alice@example.com', true],
    ['example.com', 'Alice@Example.COM ', true],
    ['example.com', 'alice@mail.example.com', false],
    ['*.example.com', 'alice@mail.example.com', true],
    ['*.example.com', 'alice@example.com', false],
    ['*@example.com', 'bob@example.com', true],
    ['sales-*@example.com', 'sales-eu@example.com', true],
    ['sales-*@example.com', 'sales@example.com', false],
    ['sales*@example.com', 'sales@example.com', true],
    ['alice@example.org', 'alice@example.org', true],
    ['alice@example.org', 'alice2@example.org', false],
    ['*', 'anyone@example.net', true],
  ])('%s against %s: %s', (pattern, address, match) => {
    expect(patternMatches(pattern, address)).toBe(match)
  })
})

describe('refusingList', () => {
  it.each([
    [[], [], 'alice@example.com', null],
    [['example.com'], ['bob@example.com'], 'bob@example.com', 'block'],
    [['example.com'], [], 'carol@example.org', 'allow'],
    [['*'], ['*'], 'alice@example.com', 'block'],
    [[], ['biz.example'], 'dave@biz.example', 'block'],
  ] as const)('allow %j, block %j, %s: refused by %s', (allow, block, address, refused) => {
    expect(refusingList({ allow, block }, address)).toBe(refused)
  })

  // The bundled server serves example.org; the allow list names example.com.
  it.each([
    ['alice@example.org', [], null],
    ['Alice@Example.ORG', [], null],
    ['alice@sub.example.org', [], 'allow'],
    ['alice@example.net', [], 'allow'],
    ['bob@example.org', ['bob@example.org'], 'block'],
    ['alice@example.org', ['bob@example.org'], null],
    ['alice@example.org', ['example.org'], 'block'],
  ] as const)('with the bundled domains, %s blocked by %j: refused by %s', (address, block, refused) => {
    expect(refusingList({ allow: ['example.com'], block }, address, ['example.org'])).toBe(refused)
  })

  it('refuses a bundled domain without a bundled server', () => {
    expect(refusingList({ allow: ['example.com'], block: [] }, 'alice@example.org')).toBe('allow')
  })
})
