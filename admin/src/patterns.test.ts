/** The address-pattern vectors the server's matcher runs too, so both sides refuse the same people. */
import { describe, expect, it } from 'vitest'
import { patternMatches } from '@/patterns'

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
