import { describe, expect, it } from 'vitest'
import { decodeEncodedWords, formatBytes, parseMimeMessage } from '@/lib/mime'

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
