import { describe, expect, it } from 'vitest'
import { charsetOf, decodeEncodedWords, decodePartText, formatBytes } from '@/lib/mime'

function bodyText(contentType: string, body: Uint8Array): string {
  return decodePartText(body, charsetOf(contentType))
}

const utf8 = (text: string) => new TextEncoder().encode(text)

describe('charsets', () => {
  it('decodes UTF-8 em dash, euro sign and CJK', () => {
    const text = 'Welcome — €5 日本語'
    expect(bodyText('text/plain; charset=utf-8', utf8(text))).toBe(text)
  })

  it('decodes every UTF-8 character with a 0x80-0x9F continuation byte', () => {
    for (let b = 0x80; b <= 0x9f; b++) {
      const char = String.fromCodePoint(0x2000 + (b - 0x80))
      const bytes = utf8(char)
      expect(Array.from(bytes)).toEqual([0xe2, 0x80, b])
      expect(bodyText('text/plain; charset=utf-8', bytes)).toBe(char)
    }
  })

  it('decodes ISO-8859-1', () => {
    expect(bodyText('text/plain; charset=ISO-8859-1', Uint8Array.from([0x47, 0x72, 0xfc, 0xdf, 0x65]))).toBe(
      'Grüße',
    )
  })

  it('decodes windows-1252 quotes, dash and euro', () => {
    const bytes = Uint8Array.from([0x93, 0x48, 0x69, 0x94, 0x20, 0x96, 0x20, 0x80])
    expect(bodyText('text/plain; charset=windows-1252', bytes)).toBe('“Hi” – €')
  })

  it('decodes Shift_JIS', () => {
    const bytes = Uint8Array.from([0x93, 0xfa, 0x96, 0x7b, 0x8c, 0xea])
    expect(bodyText('text/plain; charset=Shift_JIS', bytes)).toBe('日本語')
  })

  it('decodes KOI8-R', () => {
    const bytes = Uint8Array.from([0xf0, 0xd2, 0xc9, 0xd7, 0xc5, 0xd4])
    expect(bodyText('text/plain; charset=KOI8-R', bytes)).toBe('Привет')
  })

  it('decodes an unknown charset label as UTF-8', () => {
    expect(bodyText('text/plain; charset=x-made-up', utf8('a — b'))).toBe('a — b')
  })

  it('decodes a missing charset as UTF-8 when the bytes are valid UTF-8', () => {
    expect(bodyText('text/plain', utf8('a — b €'))).toBe('a — b €')
  })

  it('decodes a missing charset as windows-1252 when the bytes are not UTF-8', () => {
    const bytes = Uint8Array.from([0x93, 0x48, 0x69, 0x94, 0x20, 0x80, 0xe9])
    expect(bodyText('text/plain', bytes)).toBe('“Hi” €é')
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

  it('decodes a UTF-8 em dash in a Q-encoded word', () => {
    expect(decodeEncodedWords('=?UTF-8?Q?a_=E2=80=94_b?=')).toBe('a — b')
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
