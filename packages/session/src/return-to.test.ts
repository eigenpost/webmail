/** Where sign-in sends the person afterwards: only a path on this site. */
import { describe, expect, it } from 'vitest'
import { safeReturnTo } from './return-to'

describe('safeReturnTo', () => {
  it.each(['/', '/mail/INBOX', '/settings/security?x=1'])('keeps the path %s', (path) => {
    expect(safeReturnTo(path)).toBe(path)
  })

  it.each([null, '', 'mail/INBOX', 'https://example.com/', '//example.com/', '/\\example.com/'])(
    'refuses %s',
    (value) => {
      expect(safeReturnTo(value)).toBe('/')
    },
  )
})
