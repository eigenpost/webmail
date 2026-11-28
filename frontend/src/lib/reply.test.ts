import { describe, expect, it } from 'vitest'
import {
  attributionLine,
  conversationReferences,
  formatAddress,
  formatAddressList,
  forwardHeaderBlock,
  forwardSubject,
  parseAddressList,
  replyRecipients,
  replySubject,
  type Address,
  type ReplyMode,
  type ReplyOriginal,
} from '@/lib/reply'

const a = (email: string, name = ''): Address => ({ name, email })

describe('parseAddressList', () => {
  it.each<[string | undefined, Address[]]>([
    [undefined, []],
    ['', []],
    ['alice@example.com', [a('alice@example.com')]],
    ['Alice Example <alice@example.com>', [a('alice@example.com', 'Alice Example')]],
    ['<alice@example.com>', [a('alice@example.com')]],
    [
      'Alice <alice@example.com>, bob@example.org',
      [a('alice@example.com', 'Alice'), a('bob@example.org')],
    ],
    ['"Example, Alice" <alice@example.com>', [a('alice@example.com', 'Example, Alice')]],
    [
      '"Example, Alice" <alice@example.com>, "Bob \\"B\\" Example" <bob@example.org>',
      [a('alice@example.com', 'Example, Alice'), a('bob@example.org', 'Bob "B" Example')],
    ],
    // Decoded encoded word with a comma, no longer quoted.
    ['Doe, Alice <alice@example.com>, bob@example.org', [a('alice@example.com', 'Doe, Alice'), a('bob@example.org')]],
    ['Ünïcode Name <alice@example.com>', [a('alice@example.com', 'Ünïcode Name')]],
    ['alice@example.com (Alice Example)', [a('alice@example.com', 'Alice Example')]],
    ['Alice <alice@example.com> (work)', [a('alice@example.com', 'Alice')]],
    [
      'Team: alice@example.com, Bob <bob@example.org>;, carol@example.net',
      [a('alice@example.com'), a('bob@example.org', 'Bob'), a('carol@example.net')],
    ],
    ['undisclosed-recipients:;', []],
    ['Undisclosed', []],
    ['alice@example.com,, ,bob@example.org', [a('alice@example.com'), a('bob@example.org')]],
    ['"a,b@example.com" <alice@example.com>', [a('alice@example.com', 'a,b@example.com')]],
  ])('%j', (header, expected) => {
    expect(parseAddressList(header)).toEqual(expected)
  })
})

describe('formatAddress', () => {
  it.each<[Address, string]>([
    [a('alice@example.com'), 'alice@example.com'],
    [a('alice@example.com', 'Alice Example'), 'Alice Example <alice@example.com>'],
    [a('alice@example.com', 'Example, Alice'), '"Example, Alice" <alice@example.com>'],
    [a('bob@example.org', 'Bob "B" Example'), '"Bob \\"B\\" Example" <bob@example.org>'],
    [a('alice@example.com', 'ALICE@example.com'), 'alice@example.com'],
  ])('%j', (address, expected) => {
    expect(formatAddress(address)).toBe(expected)
  })

  it('round-trips through parseAddressList', () => {
    const list = [a('alice@example.com', 'Example, Alice'), a('bob@example.org', 'Bob "B" Example'), a('carol@example.net')]
    expect(parseAddressList(formatAddressList(list))).toEqual(list)
  })
})

describe('replyRecipients', () => {
  const own = ['me@example.com', 'Me.Alt@Example.net']
  const emails = (list: Address[]) => list.map((address) => address.email)

  it.each<[string, ReplyOriginal, ReplyMode, string[], string[]]>([
    ['reply → From', { from: 'Alice <alice@example.com>', to: 'me@example.com' }, 'reply', ['alice@example.com'], []],
    [
      'reply → every Reply-To address',
      { from: 'alice@example.com', replyTo: 'list@example.org, Bob <bob@example.org>', to: 'me@example.com' },
      'reply',
      ['list@example.org', 'bob@example.org'],
      [],
    ],
    [
      'reply all → Cc = To + Cc minus own',
      {
        from: 'alice@example.com',
        to: 'me@example.com, bob@example.org',
        cc: 'carol@example.net, ME.ALT@example.net',
      },
      'replyAll',
      ['alice@example.com'],
      ['bob@example.org', 'carol@example.net'],
    ],
    [
      'reply all dedupes case-insensitively and drops To from Cc',
      {
        from: 'Alice <alice@example.com>',
        to: 'ALICE@example.com, bob@example.org, Bob B <BOB@example.org>',
        cc: 'bob@example.org, carol@example.net',
      },
      'replyAll',
      ['alice@example.com'],
      ['bob@example.org', 'carol@example.net'],
    ],
    [
      'reply all with Reply-To',
      { from: 'alice@example.com', replyTo: 'list@example.org', to: 'list@example.org, me@example.com', cc: 'alice@example.com' },
      'replyAll',
      ['list@example.org'],
      ['alice@example.com'],
    ],
    [
      'reply to own sent mail → original To',
      { from: 'Me <me@example.com>', to: 'bob@example.org, carol@example.net', cc: 'dave@example.com' },
      'reply',
      ['bob@example.org', 'carol@example.net'],
      [],
    ],
    [
      'reply all to own sent mail → original To, Cc kept',
      { from: 'me@example.com', to: 'bob@example.org', cc: 'dave@example.com, me.alt@example.net, bob@example.org' },
      'replyAll',
      ['bob@example.org'],
      ['dave@example.com'],
    ],
    [
      'own sent mail from another connected account',
      { from: 'me.alt@example.net', to: 'bob@example.org, me@example.com' },
      'reply',
      ['bob@example.org'],
      [],
    ],
    [
      'mail to yourself → yourself',
      { from: 'me@example.com', to: 'me@example.com' },
      'replyAll',
      ['me@example.com'],
      [],
    ],
    [
      'Reply-To pointing at yourself → yourself',
      { from: 'alice@example.com', replyTo: 'me@example.com', to: 'me@example.com', cc: 'bob@example.org' },
      'replyAll',
      ['me@example.com'],
      ['bob@example.org'],
    ],
    ['no From', { to: 'me@example.com' }, 'reply', [], []],
  ])('%s', (_label, original, mode, to, cc) => {
    const result = replyRecipients(original, mode, own)
    expect(emails(result.to)).toEqual(to)
    expect(emails(result.cc)).toEqual(cc)
  })

  it('keeps display names', () => {
    const result = replyRecipients(
      { from: '"Example, Alice" <alice@example.com>', to: 'me@example.com, Bob <bob@example.org>' },
      'replyAll',
      own,
    )
    expect(result).toEqual({ to: [a('alice@example.com', 'Example, Alice')], cc: [a('bob@example.org', 'Bob')] })
  })
})

describe('replySubject', () => {
  // Vectors from docs/api/compose-and-drafts.md#test-vectors-reply-and-forward, verbatim.
  it.each([
    ['Lunch', 'Re: Lunch'],
    ['Re: Lunch', 'Re: Lunch'],
    ['AW: Lunch', 'AW: Lunch'],
    ['RE:Lunch', 'RE:Lunch'],
    ['Re[2]: Lunch', 'Re[2]: Lunch'],
  ])('contract: %s → %s', (subject, expected) => {
    expect(replySubject(subject)).toBe(expected)
  })

  it.each<[string | undefined, string]>([
    ['Antw: Lunch', 'Antw: Lunch'],
    ['RIF: Lunch', 'RIF: Lunch'],
    ['R: Lunch', 'R: Lunch'],
    ['VS: Lunch', 'VS: Lunch'],
    ['SV: Lunch', 'SV: Lunch'],
    ['re : Lunch', 're : Lunch'],
    ['RE [3]:Lunch', 'RE [3]:Lunch'],
    ['Fwd: Lunch', 'Re: Fwd: Lunch'],
    ['FW: Lunch', 'Re: FW: Lunch'],
    ['Return policy', 'Re: Return policy'],
    ['R2: plans', 'Re: R2: plans'],
    ['Rex: Lunch', 'Re: Rex: Lunch'],
    ['  Lunch ', 'Re: Lunch'],
    ['', 'Re: '],
    ['   ', 'Re: '],
    [undefined, 'Re: '],
  ])('%j → %j', (subject, expected) => {
    expect(replySubject(subject)).toBe(expected)
  })
})

describe('forwardSubject', () => {
  // Vectors from docs/api/compose-and-drafts.md#test-vectors-reply-and-forward, verbatim.
  it.each([
    ['Lunch', 'Fwd: Lunch'],
    ['Re: Lunch', 'Fwd: Re: Lunch'],
    ['Fwd: Lunch', 'Fwd: Lunch'],
    ['WG: Lunch', 'WG: Lunch'],
  ])('contract: %s → %s', (subject, expected) => {
    expect(forwardSubject(subject)).toBe(expected)
  })

  it.each<[string | undefined, string]>([
    ['FW: Lunch', 'FW: Lunch'],
    ['fwd:Lunch', 'fwd:Lunch'],
    ['Fw[2]: Lunch', 'Fw[2]: Lunch'],
    ['AW: Lunch', 'Fwd: AW: Lunch'],
    ['Fwdx: Lunch', 'Fwd: Fwdx: Lunch'],
    ['', 'Fwd: '],
    [undefined, 'Fwd: '],
  ])('%j → %j', (subject, expected) => {
    expect(forwardSubject(subject)).toBe(expected)
  })
})

describe('attributionLine', () => {
  const date = 'Tue, 20 Oct 2026 09:30:00 +0200'
  it.each<[string | undefined, string | undefined, string, string, string]>([
    [date, 'Alice Example <alice@example.com>', 'en-GB', 'UTC', 'On 20 Oct 2026, 07:30, Alice Example wrote:'],
    [date, 'alice@example.com', 'de-DE', 'UTC', 'On 20.10.2026, 07:30, alice@example.com wrote:'],
    [date, '"Example, Alice" <alice@example.com>', 'en-GB', 'Europe/Berlin', 'On 20 Oct 2026, 09:30, Example, Alice wrote:'],
    ['Tue, 20 Oct 2026 09:30:00 +0000 (UTC)', 'Bob <bob@example.org>', 'en-GB', 'UTC', 'On 20 Oct 2026, 09:30, Bob wrote:'],
    ['not a date', 'Alice <alice@example.com>', 'en-GB', 'UTC', 'Alice wrote:'],
    [undefined, 'Alice <alice@example.com>', 'en-GB', 'UTC', 'Alice wrote:'],
    ['', 'bob@example.org', 'en-GB', 'UTC', 'bob@example.org wrote:'],
    [undefined, 'Undisclosed', 'en-GB', 'UTC', 'Undisclosed wrote:'],
    [undefined, undefined, 'en-GB', 'UTC', '(unknown sender) wrote:'],
  ])('%j from %j', (dateHeader, from, locale, timeZone, expected) => {
    expect(attributionLine(dateHeader, from, locale, timeZone)).toBe(expected)
  })

  it('prints the time on a chosen clock', () => {
    const plain = (text: string) => text.replace(/\s/g, ' ')
    const from = 'Alice <alice@example.com>'
    expect(attributionLine(date, from, 'en-GB', 'UTC', '24h')).toBe('On 20 Oct 2026, 07:30, Alice wrote:')
    expect(attributionLine(date, from, 'en-US', 'UTC', '24h')).toBe('On Oct 20, 2026, 07:30, Alice wrote:')
    expect(plain(attributionLine(date, from, 'en-US', 'UTC', '12h'))).toBe('On Oct 20, 2026, 7:30 AM, Alice wrote:')
    expect(plain(attributionLine(date, from, 'en-GB', 'UTC', '12h'))).toBe('On 20 Oct 2026, 7:30 am, Alice wrote:')
    expect(attributionLine(date, from, 'de-DE', 'UTC', '24h')).toBe('On 20.10.2026, 07:30, Alice wrote:')
    expect(plain(attributionLine(date, from, 'de-DE', 'UTC', '12h'))).toBe('On 20.10.2026, 7:30 AM, Alice wrote:')
    // An afternoon hour on both clocks.
    const afternoon = 'Tue, 20 Oct 2026 16:05:00 +0000'
    expect(attributionLine(afternoon, from, 'en-US', 'UTC', '24h')).toBe('On Oct 20, 2026, 16:05, Alice wrote:')
    expect(plain(attributionLine(afternoon, from, 'de-DE', 'UTC', '12h'))).toBe('On 20.10.2026, 4:05 PM, Alice wrote:')
    expect(attributionLine('not a date', from, 'en-GB', 'UTC', '12h')).toBe('Alice wrote:')
  })
})

describe('conversationReferences', () => {
  const ids = (from: number, to: number) => Array.from({ length: to - from + 1 }, (_, i) => `<r${from + i}@x>`)

  // Vectors from docs/api/compose-and-drafts.md#test-vectors-reply-and-forward, verbatim.
  it.each<[string | undefined, string, string[]]>([
    [undefined, '<a@x>', ['<a@x>']],
    ['<r1@x> <r2@x>', '<a@x>', ['<r1@x>', '<r2@x>', '<a@x>']],
    [ids(1, 15).join(' '), '<a@x>', ['<r1@x>', ...ids(7, 15), '<a@x>']],
  ])('contract: %j + %s', (references, messageId, expected) => {
    const result = conversationReferences({ references, messageId })
    expect(result).toEqual({ inReplyTo: messageId, references: expected })
    expect(result.references).toHaveLength(Math.min(expected.length, 11))
  })

  it.each<[ReplyOriginal, { inReplyTo?: string; references?: string[] }]>([
    [{}, {}],
    [{ references: '<r1@x>' }, {}],
    [{ messageId: '' }, {}],
    [{ messageId: 'not an id' }, {}],
    [{ messageId: 'a@x' }, { inReplyTo: '<a@x>', references: ['<a@x>'] }],
    [{ messageId: ' <a@x> ' }, { inReplyTo: '<a@x>', references: ['<a@x>'] }],
    // Folded and comma-separated References, junk skipped.
    [{ messageId: '<a@x>', references: '<r1@x>,\r\n <r2@x> junk <bad id@x>' }, { inReplyTo: '<a@x>', references: ['<r1@x>', '<r2@x>', '<a@x>'] }],
    // The id itself already in References is not repeated.
    [{ messageId: '<a@x>', references: '<r1@x> <a@x>' }, { inReplyTo: '<a@x>', references: ['<r1@x>', '<a@x>'] }],
    // Exactly 11 is kept whole.
    [{ messageId: '<a@x>', references: ids(1, 10).join(' ') }, { inReplyTo: '<a@x>', references: [...ids(1, 10), '<a@x>'] }],
  ])('%j', (original, expected) => {
    expect(conversationReferences(original)).toEqual(expected)
  })
})

describe('forwardHeaderBlock', () => {
  it('lists From, Date, Subject, To and Cc', () => {
    expect(
      forwardHeaderBlock({
        from: 'Alice <alice@example.com>',
        date: 'Tue, 20 Oct 2026 09:30:00 +0200',
        subject: 'Lunch',
        to: 'bob@example.org',
        cc: 'carol@example.net',
      }),
    ).toBe(
      [
        '---------- Forwarded message ----------',
        'From: Alice <alice@example.com>',
        'Date: Tue, 20 Oct 2026 09:30:00 +0200',
        'Subject: Lunch',
        'To: bob@example.org',
        'Cc: carol@example.net',
      ].join('\n'),
    )
  })

  it('leaves out absent headers', () => {
    expect(forwardHeaderBlock({ from: 'alice@example.com', subject: 'Lunch', to: 'bob@example.org', cc: ' ' })).toBe(
      ['---------- Forwarded message ----------', 'From: alice@example.com', 'Subject: Lunch', 'To: bob@example.org'].join(
        '\n',
      ),
    )
  })
})
