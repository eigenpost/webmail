/** The mailto vectors (docs/api/pages-and-branding.md#test-vectors-mailto-links). */
import { describe, expect, it } from 'vitest'
import { parseMailto, type MailtoFields } from './mailto'

function fields(partial: Partial<MailtoFields>): MailtoFields {
  return { to: [], cc: [], bcc: [], subject: '', body: '', ...partial }
}

describe('parseMailto', () => {
  it.each<[string, MailtoFields]>([
    ['mailto:alice@example.com', fields({ to: ['alice@example.com'] })],
    [
      'mailto:alice@example.com,bob@example.org?subject=Hi%20there',
      fields({ to: ['alice@example.com', 'bob@example.org'], subject: 'Hi there' }),
    ],
    [
      'mailto:?to=alice@example.com&cc=bob@example.org&bcc=carol@example.net',
      fields({ to: ['alice@example.com'], cc: ['bob@example.org'], bcc: ['carol@example.net'] }),
    ],
    ['mailto:alice@example.com?body=Line%201%0D%0ALine%202', fields({ to: ['alice@example.com'], body: 'Line 1\nLine 2' })],
    ['mailto:alice@example.com?to=bob@example.org', fields({ to: ['alice@example.com', 'bob@example.org'] })],
    [
      'mailto:alice@example.com?in-reply-to=%3Cx%40example.com%3E&subject=Re',
      fields({ to: ['alice@example.com'], subject: 'Re' }),
    ],
    ['MAILTO:Alice%40example.com', fields({ to: ['Alice@example.com'] })],
    ['mailto:alice@example.com?subject=%E0%A4', fields({ to: ['alice@example.com'] })],
  ])('%s', (link, expected) => {
    expect(parseMailto(link)).toEqual(expected)
  })

  it('is not a mailto link: https://example.com', () => {
    expect(parseMailto('https://example.com')).toBeNull()
  })
})
