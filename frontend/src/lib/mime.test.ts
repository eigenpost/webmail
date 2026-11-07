import { describe, expect, it } from 'vitest'
import {
  binaryStringToBytes,
  bytesToBinaryString,
  decodeEncodedWords,
  formatBytes,
  parseMimeMessage,
} from '@/lib/mime'

/** Builds a raw message the way message-view does: ASCII headers + body bytes → binary string. */
function rawMessage(headers: string, body: Uint8Array): string {
  const head = new TextEncoder().encode(`${headers}\r\n\r\n`)
  const bytes = new Uint8Array(head.length + body.length)
  bytes.set(head)
  bytes.set(body, head.length)
  return bytesToBinaryString(bytes)
}

function bodyText(headers: string, body: Uint8Array): string | undefined {
  return parseMimeMessage(rawMessage(headers, body)).textPart?.text
}

const utf8 = (text: string) => new TextEncoder().encode(text)

describe('binary string', () => {
  it('round-trips every byte value', () => {
    const all = Uint8Array.from({ length: 256 }, (_, i) => i)
    const binary = bytesToBinaryString(all)

    expect(binary).toHaveLength(256)
    for (let i = 0; i < 256; i++) expect(binary.charCodeAt(i)).toBe(i)
    expect(Array.from(binaryStringToBytes(binary))).toEqual(Array.from(all))
  })

  it('round-trips input longer than one chunk', () => {
    const big = Uint8Array.from({ length: 0x8000 * 3 + 17 }, (_, i) => (i * 31) % 256)

    expect(binaryStringToBytes(bytesToBinaryString(big))).toEqual(big)
  })
})

describe('charsets', () => {
  it('decodes UTF-8 em dash, euro sign and CJK', () => {
    const text = 'Welcome — €5 日本語'
    expect(bodyText('Content-Type: text/plain; charset=utf-8', utf8(text))).toBe(text)
  })

  it('decodes every UTF-8 character with a 0x80-0x9F continuation byte', () => {
    for (let b = 0x80; b <= 0x9f; b++) {
      const char = String.fromCodePoint(0x2000 + (b - 0x80))
      const bytes = utf8(char)
      expect(Array.from(bytes)).toEqual([0xe2, 0x80, b])
      expect(bodyText('Content-Type: text/plain; charset=utf-8', bytes)).toBe(char)
    }
  })

  it('decodes ISO-8859-1', () => {
    expect(bodyText('Content-Type: text/plain; charset=ISO-8859-1', Uint8Array.from([0x47, 0x72, 0xfc, 0xdf, 0x65]))).toBe(
      'Grüße',
    )
  })

  it('decodes windows-1252 quotes, dash and euro', () => {
    const bytes = Uint8Array.from([0x93, 0x48, 0x69, 0x94, 0x20, 0x96, 0x20, 0x80])
    expect(bodyText('Content-Type: text/plain; charset=windows-1252', bytes)).toBe('“Hi” – €')
  })

  it('decodes Shift_JIS', () => {
    const bytes = Uint8Array.from([0x93, 0xfa, 0x96, 0x7b, 0x8c, 0xea])
    expect(bodyText('Content-Type: text/plain; charset=Shift_JIS', bytes)).toBe('日本語')
  })

  it('decodes KOI8-R', () => {
    const bytes = Uint8Array.from([0xf0, 0xd2, 0xc9, 0xd7, 0xc5, 0xd4])
    expect(bodyText('Content-Type: text/plain; charset=KOI8-R', bytes)).toBe('Привет')
  })

  it('decodes an unknown charset label as UTF-8', () => {
    expect(bodyText('Content-Type: text/plain; charset=x-made-up', utf8('a — b'))).toBe('a — b')
  })

  it('decodes a missing charset as UTF-8 when the bytes are valid UTF-8', () => {
    expect(bodyText('Content-Type: text/plain', utf8('a — b €'))).toBe('a — b €')
    expect(bodyText('Subject: none', utf8('a — b €'))).toBe('a — b €')
  })

  it('decodes a missing charset as windows-1252 when the bytes are not UTF-8', () => {
    const bytes = Uint8Array.from([0x93, 0x48, 0x69, 0x94, 0x20, 0x80, 0xe9])
    expect(bodyText('Content-Type: text/plain', bytes)).toBe('“Hi” €é')
  })

  it('decodes a UTF-8 em dash in quoted-printable', () => {
    const raw = 'Content-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\na =E2=80=94 b'
    expect(parseMimeMessage(raw).textPart?.text).toBe('a — b')
  })
})

describe('parseMimeMessage', () => {
  it('parses a bare single-part text/plain message', () => {
    const raw = 'From: a@example.com\r\nSubject: Hi\r\n\r\nHello world.'
    const parsed = parseMimeMessage(raw)

    expect(parsed.textPart?.text).toBe('Hello world.')
    expect(parsed.htmlPart).toBeNull()
    expect(parsed.attachments).toHaveLength(0)
  })

  it('decodes quoted-printable text/plain bodies', () => {
    const raw =
      'Content-Type: text/plain; charset=utf-8\r\n' +
      'Content-Transfer-Encoding: quoted-printable\r\n\r\n' +
      'Caf=C3=A9 au lait=\r\n, right here.'

    const parsed = parseMimeMessage(raw)

    expect(parsed.textPart?.text).toBe('Café au lait, right here.')
  })

  it('decodes base64 text/plain bodies', () => {
    const body = Buffer.from('Hello, base64 world!').toString('base64')
    const raw = `Content-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: base64\r\n\r\n${body}`

    const parsed = parseMimeMessage(raw)

    expect(parsed.textPart?.text).toBe('Hello, base64 world!')
  })

  it('decodes a non-UTF-8 charset correctly', () => {
    // 0xE9 in ISO-8859-1/Windows-1252 is 'é'; decoding as UTF-8 would mojibake it.
    const raw =
      'Content-Type: text/plain; charset=iso-8859-1\r\n' +
      'Content-Transfer-Encoding: 8bit\r\n\r\n' +
      'caf\xe9'

    const parsed = parseMimeMessage(raw)

    expect(parsed.textPart?.text).toBe('café')
  })

  it('picks the text/plain and text/html parts out of multipart/alternative', () => {
    const raw = [
      'Content-Type: multipart/alternative; boundary="B1"',
      '',
      '--B1',
      'Content-Type: text/plain; charset=utf-8',
      '',
      'Plain version.',
      '--B1',
      'Content-Type: text/html; charset=utf-8',
      '',
      '<p>HTML version.</p>',
      '--B1--',
      '',
    ].join('\r\n')

    const parsed = parseMimeMessage(raw)

    expect(parsed.textPart?.text).toBe('Plain version.')
    expect(parsed.htmlPart?.text).toBe('<p>HTML version.</p>')
  })

  it('lists a non-text part in multipart/mixed as an attachment with a usable part path', () => {
    const raw = [
      'Content-Type: multipart/mixed; boundary="B1"',
      '',
      '--B1',
      'Content-Type: text/plain; charset=utf-8',
      '',
      'See attached.',
      '--B1',
      'Content-Type: application/pdf; name="report.pdf"',
      'Content-Disposition: attachment; filename="report.pdf"',
      'Content-Transfer-Encoding: base64',
      '',
      Buffer.from('not a real pdf').toString('base64'),
      '--B1--',
      '',
    ].join('\r\n')

    const parsed = parseMimeMessage(raw)

    expect(parsed.textPart?.text).toBe('See attached.')
    expect(parsed.attachments).toHaveLength(1)
    expect(parsed.attachments[0]).toMatchObject({ partPath: '2', filename: 'report.pdf', mimeType: 'application/pdf' })
  })

  it('recurses into a nested multipart/alternative inside multipart/mixed with dotted part paths', () => {
    const raw = [
      'Content-Type: multipart/mixed; boundary="OUTER"',
      '',
      '--OUTER',
      'Content-Type: multipart/alternative; boundary="INNER"',
      '',
      '--INNER',
      'Content-Type: text/plain; charset=utf-8',
      '',
      'Plain nested.',
      '--INNER',
      'Content-Type: text/html; charset=utf-8',
      '',
      '<p>HTML nested.</p>',
      '--INNER--',
      '--OUTER',
      'Content-Type: image/png; name="pic.png"',
      'Content-Disposition: attachment; filename="pic.png"',
      'Content-Transfer-Encoding: base64',
      '',
      Buffer.from('fake png bytes').toString('base64'),
      '--OUTER--',
      '',
    ].join('\r\n')

    const parsed = parseMimeMessage(raw)

    expect(parsed.textPart?.text).toBe('Plain nested.')
    expect(parsed.htmlPart?.text).toBe('<p>HTML nested.</p>')
    expect(parsed.attachments[0]?.partPath).toBe('2')
  })

  it('round-trips CJK and emoji text through UTF-8 base64', () => {
    const body = Buffer.from('こんにちは世界 🎉 café').toString('base64')
    const raw = `Content-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: base64\r\n\r\n${body}`

    const parsed = parseMimeMessage(raw)

    expect(parsed.textPart?.text).toBe('こんにちは世界 🎉 café')
  })

  it('does not throw on a multipart message missing its closing boundary delimiter', () => {
    const raw = [
      'Content-Type: multipart/mixed; boundary="B1"',
      '',
      '--B1',
      'Content-Type: text/plain; charset=utf-8',
      '',
      'Truncated stream, no closing --B1-- ever arrives.',
    ].join('\r\n')

    expect(() => parseMimeMessage(raw)).not.toThrow()
    expect(parseMimeMessage(raw).textPart?.text).toContain('Truncated stream')
  })

  it('falls back to utf-8 for an unrecognized charset label instead of throwing', () => {
    const raw = 'Content-Type: text/plain; charset=x-made-up-charset\r\n\r\nHello.'

    expect(() => parseMimeMessage(raw)).not.toThrow()
    expect(parseMimeMessage(raw).textPart?.text).toBe('Hello.')
  })

  it('treats a message with no readable text and only an attachment as having no body parts', () => {
    const raw = [
      'Content-Type: multipart/mixed; boundary="B1"',
      '',
      '--B1',
      'Content-Type: application/zip; name="archive.zip"',
      'Content-Disposition: attachment; filename="archive.zip"',
      'Content-Transfer-Encoding: base64',
      '',
      Buffer.from('zip bytes').toString('base64'),
      '--B1--',
      '',
    ].join('\r\n')

    const parsed = parseMimeMessage(raw)

    expect(parsed.textPart).toBeNull()
    expect(parsed.htmlPart).toBeNull()
    expect(parsed.attachments).toHaveLength(1)
  })
})

describe('decodeEncodedWords', () => {
  it('decodes a UTF-8 base64 encoded-word', () => {
    const encoded = `=?UTF-8?B?${Buffer.from('Café Meeting').toString('base64')}?=`
    expect(decodeEncodedWords(encoded)).toBe('Café Meeting')
  })

  it('decodes a Q-encoded word with underscores as spaces', () => {
    expect(decodeEncodedWords('=?UTF-8?Q?Hello_World?=')).toBe('Hello World')
  })

  it('passes plain ASCII text through unchanged', () => {
    expect(decodeEncodedWords('Plain Subject')).toBe('Plain Subject')
  })
})

describe('formatBytes', () => {
  it('formats small byte counts as bytes', () => {
    expect(formatBytes(512)).toBe('512 B')
  })

  it('formats kilobytes and megabytes with one decimal under 10', () => {
    expect(formatBytes(2048)).toBe('2.0 KB')
    expect(formatBytes(5 * 1024 * 1024)).toBe('5.0 MB')
  })
})
