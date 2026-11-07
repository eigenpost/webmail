import { describe, expect, it } from 'vitest'
import { linkify } from '@/lib/linkify'

describe('linkify', () => {
  it('returns plain text unchanged as one piece', () => {
    expect(linkify('No links here.')).toEqual([{ kind: 'text', text: 'No links here.' }])
    expect(linkify('')).toEqual([])
  })

  it('links http and https URLs, leaving sentence punctuation outside', () => {
    expect(linkify('See https://example.com/a?b=1&c=2. Or http://example.org!')).toEqual([
      { kind: 'text', text: 'See ' },
      { kind: 'link', text: 'https://example.com/a?b=1&c=2', href: 'https://example.com/a?b=1&c=2' },
      { kind: 'text', text: '. Or ' },
      { kind: 'link', text: 'http://example.org', href: 'http://example.org' },
      { kind: 'text', text: '!' },
    ])
  })

  it('keeps a closing bracket the URL opened, drops one it did not', () => {
    expect(linkify('(https://example.com/wiki/A_(b))')).toEqual([
      { kind: 'text', text: '(' },
      { kind: 'link', text: 'https://example.com/wiki/A_(b)', href: 'https://example.com/wiki/A_(b)' },
      { kind: 'text', text: ')' },
    ])
  })

  it('links email addresses with mailto:', () => {
    expect(linkify('Write to alice.smith+tag@mail.example.com.')).toEqual([
      { kind: 'text', text: 'Write to ' },
      { kind: 'link', text: 'alice.smith+tag@mail.example.com', href: 'mailto:alice.smith+tag@mail.example.com' },
      { kind: 'text', text: '.' },
    ])
  })

  it('does not link an address inside a URL separately, nor other schemes', () => {
    expect(linkify('https://example.com/?u=bob@example.com javascript:alert(1) ftp://example.net')).toEqual([
      { kind: 'link', text: 'https://example.com/?u=bob@example.com', href: 'https://example.com/?u=bob@example.com' },
      { kind: 'text', text: ' javascript:alert(1) ftp://example.net' },
    ])
  })

  it('stops a URL at markup characters', () => {
    expect(linkify('<https://example.com/x>"')).toEqual([
      { kind: 'text', text: '<' },
      { kind: 'link', text: 'https://example.com/x', href: 'https://example.com/x' },
      { kind: 'text', text: '>"' },
    ])
  })
})
