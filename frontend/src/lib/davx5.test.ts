import { describe, expect, it } from 'vitest'
import { davx5Link } from './davx5'

// The contract's vectors (docs/api/calendar.md, Phone setup).
describe('davx5Link', () => {
  it.each([
    [
      { url: 'https://mail.example.com/dav/cal/', username: 'alice@example.com' },
      'davx5://alice%40example.com@mail.example.com/dav/cal/',
    ],
    [{ url: 'https://cal.example.org:8443/dav/', username: 'bob' }, 'davx5://bob@cal.example.org:8443/dav/'],
  ])('builds the link for %o', (sync, link) => {
    expect(davx5Link(sync)).toBe(link)
  })
})
