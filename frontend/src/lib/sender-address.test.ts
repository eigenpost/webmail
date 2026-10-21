import { describe, expect, it } from 'vitest'
import { senderAddress } from '@/lib/sender-address'

describe('senderAddress', () => {
  it.each([
    ['Alice Example <Alice@Example.com>', 'alice@example.com'],
    ['"Example, Bob" <bob@example.org>', 'bob@example.org'],
    ['bob@example.net', 'bob@example.net'],
    ['  BOB@Example.net ', 'bob@example.net'],
    ['Alice <alice@example.com>, Bob <bob@example.org>', 'alice@example.com'],
    ['Undisclosed', null],
    ['', null],
    [undefined, null],
  ])('%s → %s', (from, expected) => {
    expect(senderAddress(from)).toBe(expected)
  })
})
