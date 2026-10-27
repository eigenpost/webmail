import { describe, expect, it } from 'vitest'
import { quoteBlocks } from '@/lib/quote-blocks'

describe('quoteBlocks', () => {
  it('keeps unquoted text as one depth-0 block', () => {
    expect(quoteBlocks('Hi\nBye')).toEqual([{ depth: 0, text: 'Hi\nBye' }])
  })

  it('splits runs by depth and removes the markers and one space', () => {
    expect(quoteBlocks('Thanks\n> sure\n> ok\n>> earlier\n> > also earlier\nBye')).toEqual([
      { depth: 0, text: 'Thanks' },
      { depth: 1, text: 'sure\nok' },
      { depth: 2, text: 'earlier\nalso earlier' },
      { depth: 0, text: 'Bye' },
    ])
  })

  it('counts a bare ">" line as quoted', () => {
    expect(quoteBlocks('> a\n>\n> b')).toEqual([{ depth: 1, text: 'a\n\nb' }])
  })

  it('reads CRLF line ends', () => {
    expect(quoteBlocks('a\r\n> b')).toEqual([
      { depth: 0, text: 'a' },
      { depth: 1, text: 'b' },
    ])
  })

  it('keeps indentation after the one space', () => {
    expect(quoteBlocks('>   code')).toEqual([{ depth: 1, text: '  code' }])
  })
})
