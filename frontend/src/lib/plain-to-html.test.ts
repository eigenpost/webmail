import { describe, expect, it } from 'vitest'
import { plainToHtml } from '@/lib/plain-to-html'

describe('plainToHtml', () => {
  it.each([
    ['', '<p></p>'],
    ['Hi', '<p>Hi</p>'],
    ['Hi\n\nBye', '<p>Hi</p><p>Bye</p>'],
    ['a\nb', '<p>a<br>b</p>'],
    ['a\r\nb', '<p>a<br>b</p>'],
    ['<tag> & "x"', '<p>&lt;tag&gt; &amp; &quot;x&quot;</p>'],
    ['> q\n>\n> r', '<blockquote><p>q</p><p>r</p></blockquote>'],
    ['On Monday Bob wrote:\n> hi', '<p>On Monday Bob wrote:</p><blockquote><p>hi</p></blockquote>'],
    ['> a\n> > b', '<blockquote><p>a<br>&gt; b</p></blockquote>'],
    ['>not a quote', '<p>&gt;not a quote</p>'],
    ['\n\n', '<p></p>'],
  ])('%j', (text, html) => {
    expect(plainToHtml(text)).toBe(html)
  })
})
