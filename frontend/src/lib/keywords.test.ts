import { describe, expect, it } from 'vitest'
import { hasKeyword, MUTED, withoutKeywords } from '@/lib/keywords'

describe('hasKeyword', () => {
  it('matches a keyword in any case, as servers hand it back', () => {
    expect(hasKeyword(['\\Seen', '$muted'], MUTED)).toBe(true)
    expect(hasKeyword(['$MUTED'], MUTED)).toBe(true)
    expect(hasKeyword(['$Muted'], '$muted')).toBe(true)
  })

  it('needs the whole keyword', () => {
    expect(hasKeyword([], MUTED)).toBe(false)
    expect(hasKeyword(['\\Seen', '$Junk'], MUTED)).toBe(false)
    expect(hasKeyword(['$Muted2', 'Muted'], MUTED)).toBe(false)
  })
})

describe('withoutKeywords', () => {
  it('drops the keywords in any case and keeps the rest in order', () => {
    expect(withoutKeywords(['\\Seen', '$muted', '\\Flagged', '$MUTED'], [MUTED])).toEqual(['\\Seen', '\\Flagged'])
  })
})
