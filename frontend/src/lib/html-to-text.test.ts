import { describe, expect, it } from 'vitest'
import { htmlToText, SIGNATURE_CLASS } from '@/lib/html-to-text'

// The HTML → plain text vectors, verbatim (docs/api/compose-and-drafts.md#test-vectors-html-to-plain-text).
describe('htmlToText (contract vectors)', () => {
  it.each([
    ['<p>Hi</p><p>Bye</p>', 'Hi\n\nBye'],
    ['<p>a<br>b</p>', 'a\nb'],
    ['<p><strong>x</strong> <em>y</em> <u>z</u></p>', 'x y z'],
    ['<ul><li>a</li><li>b</li></ul>', '- a\n- b'],
    ['<ol><li>a</li><li>b</li></ol>', '1. a\n2. b'],
    ['<ul><li>a<ul><li>b</li></ul></li></ul>', '- a\n  - b'],
    ['<p><a href="https://example.com">site</a></p>', 'site <https://example.com>'],
    ['<p><a href="https://example.com">https://example.com</a></p>', 'https://example.com'],
    ['<blockquote><p>q</p><p>r</p></blockquote>', '> q\n>\n> r'],
    [`<p>Hi</p><div class="${SIGNATURE_CLASS}"><p>Alice</p></div>`, 'Hi\n\n-- \nAlice'],
    ['<p>&lt;tag&gt; &amp;</p>', '<tag> &'],
    ['<blockquote><table><tr><td>A</td><td>B</td></tr></table></blockquote>', '> A B'],
  ])('%s', (html, text) => {
    expect(htmlToText(html)).toBe(text)
  })
})

describe('htmlToText', () => {
  it('skips head, style and script', () => {
    expect(htmlToText('<html><head><style>p{color:red}</style></head><body><p>Hi</p><script>x()</script></body></html>')).toBe('Hi')
  })

  it('writes a mailto link whose text is the address as the address', () => {
    expect(htmlToText('<p><a href="mailto:bob@example.com">bob@example.com</a></p>')).toBe('bob@example.com')
  })

  it('puts a signature with several lines after "-- "', () => {
    expect(htmlToText(`<p>Hi</p><div class="${SIGNATURE_CLASS}"><p>Alice<br>example.com</p></div>`)).toBe(
      'Hi\n\n-- \nAlice\nexample.com',
    )
  })

  it('leaves an empty signature out', () => {
    expect(htmlToText(`<p>Hi</p><div class="${SIGNATURE_CLASS}"><p></p></div>`)).toBe('Hi')
  })

  it('quotes nested blockquotes twice', () => {
    expect(htmlToText('<blockquote><p>a</p><blockquote><p>b</p></blockquote></blockquote>')).toBe('> a\n>\n> > b')
  })
})
