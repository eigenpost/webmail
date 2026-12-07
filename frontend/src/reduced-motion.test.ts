import { describe, expect, it } from 'vitest'
import css from '@eigenpost/ui/styles.css?raw'

/** The block that follows `opener` up to its matching closing brace. */
function blockAfter(text: string, opener: string): string {
  const start = text.indexOf(opener)
  expect(start, `${opener} in @eigenpost/ui styles.css`).toBeGreaterThanOrEqual(0)
  const open = text.indexOf('{', start)
  let depth = 0
  for (let i = open; i < text.length; i++) {
    if (text[i] === '{') depth++
    if (text[i] === '}' && --depth === 0) return text.slice(open + 1, i)
  }
  throw new Error(`unclosed ${opener}`)
}

// jsdom applies no Tailwind variants, so the rule is read as text.
describe('the reduced-motion rule', () => {
  it('follows the device setting and the app setting', () => {
    const variant = blockAfter(css, '@custom-variant reduced-motion')
    expect(variant).toContain('@media (prefers-reduced-motion: reduce)')
    expect(variant).toContain('[data-motion=always]')
  })

  it('makes every transition and animation instant', () => {
    const rule = blockAfter(css, '@variant reduced-motion')
    const all = blockAfter(rule, '&, *, *::before, *::after')
    expect(all).toMatch(/transition-duration:\s*0\.01ms\s*!important/)
    expect(all).toMatch(/animation-duration:\s*0\.01ms\s*!important/)
  })

  it('keeps a motion-fade element fading opacity only, for at most 150 ms', () => {
    const rule = blockAfter(css, '@variant reduced-motion')
    const fade = blockAfter(rule, '& .motion-fade')
    expect(fade).toMatch(/transition-property:\s*opacity\s*!important/)
    expect(fade).toContain('transition-duration: min(var(--tw-duration, 150ms), 150ms) !important')
    // After the catch-all, so it wins over it at equal importance.
    expect(rule.indexOf('& .motion-fade')).toBeGreaterThan(rule.indexOf('&, *, *::before, *::after'))
  })
})
