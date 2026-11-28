import { describe, expect, it } from 'vitest'
import { withContactsFirst } from '@/hooks/use-contacts'

describe('withContactsFirst', () => {
  // The suggestion vector (docs/api/contacts.md#test-vectors-suggestions).
  it('lists contacts first, one entry per address, a contact name winning', () => {
    const merged = withContactsFirst(
      [{ id: '1', name: 'Alice Doe', addresses: ['alice@example.org'], note: '' }],
      [
        { name: '', address: 'Alice@Example.org', sent: 3, received: 1 },
        { name: '', address: 'alan@example.net', sent: 1, received: 0 },
      ],
    )
    expect(merged.map((person) => [person.name, person.address])).toEqual([
      ['Alice Doe', 'alice@example.org'],
      ['', 'alan@example.net'],
    ])
  })

  it('offers each of a contact’s addresses', () => {
    const merged = withContactsFirst([{ id: '1', name: 'Bob', addresses: ['bob@example.net', 'bob@example.org'], note: '' }], [])
    expect(merged.map((person) => person.address)).toEqual(['bob@example.net', 'bob@example.org'])
  })
})
