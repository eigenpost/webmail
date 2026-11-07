/**
 * The contrast table of specs/019 contracts/ui.md, computed from the token values in
 * index.css (both themes): WCAG 2 contrast from each oklch value's relative luminance.
 */
import { describe, expect, it } from 'vitest'
import css from './index.css?raw'

/** `-high`: with `data-contrast="high"` on <html> (specs/020 R11). */
type Theme = 'light' | 'dark' | 'light-high' | 'dark-high'

/** The custom properties declared directly in the block opened by `selector {`. */
function declarations(selector: string): Map<string, string> {
  const start = css.indexOf(`${selector} {`)
  if (start === -1) throw new Error(`no ${selector} block in index.css`)
  const end = css.indexOf('}', start)
  const tokens = new Map<string, string>()
  for (const match of css.slice(start, end).matchAll(/(--[\w-]+)\s*:\s*([^;]+);/g)) {
    tokens.set(match[1], match[2].trim())
  }
  return tokens
}

const themes: Record<Theme, Map<string, string>> = {
  light: declarations(':root'),
  dark: new Map([...declarations(':root'), ...declarations('.dark')]),
  'light-high': new Map([...declarations(':root'), ...declarations(':root[data-contrast=high]')]),
  'dark-high': new Map([
    ...declarations(':root'),
    ...declarations('.dark'),
    ...declarations(':root.dark[data-contrast=high]'),
  ]),
}

/** A token's value with `var(--x)` references followed. */
function resolve(theme: Theme, token: string, seen: string[] = []): string {
  if (seen.includes(token)) throw new Error(`var() cycle at ${token}`)
  const value = themes[theme].get(token)
  if (value === undefined) throw new Error(`${token} is not set in the ${theme} theme`)
  const reference = /^var\((--[\w-]+)\)$/.exec(value)
  return reference ? resolve(theme, reference[1], [...seen, token]) : value
}

/** Relative luminance of an opaque `oklch(L C H)` (OKLab → linear sRGB, clipped). */
function luminance(value: string): number {
  const match = /^oklch\(\s*([\d.]+)\s+([\d.]+)\s+([\d.]+)\s*\)$/.exec(value)
  if (match === null) throw new Error(`not an opaque oklch() colour: ${value}`)
  const [lightness, chroma, hue] = match.slice(1).map(Number)
  const a = chroma * Math.cos((hue * Math.PI) / 180)
  const b = chroma * Math.sin((hue * Math.PI) / 180)
  const l = (lightness + 0.3963377774 * a + 0.2158037573 * b) ** 3
  const m = (lightness - 0.1055613458 * a - 0.0638541728 * b) ** 3
  const s = (lightness - 0.0894841775 * a - 1.291485548 * b) ** 3
  const clip = (channel: number) => Math.min(1, Math.max(0, channel))
  const red = clip(4.0767416621 * l - 3.3077115913 * m + 0.2309699292 * s)
  const green = clip(-1.2684380046 * l + 2.6097574011 * m - 0.3413193965 * s)
  const blue = clip(-0.0041960863 * l - 0.7034186147 * m + 1.707614701 * s)
  return 0.2126 * red + 0.7152 * green + 0.0722 * blue
}

function contrast(theme: Theme, foreground: string, background: string): number {
  const [x, y] = [luminance(resolve(theme, foreground)), luminance(resolve(theme, background))]
  return (Math.max(x, y) + 0.05) / (Math.min(x, y) + 0.05)
}

const bothThemes: Theme[] = ['light', 'dark']
const surfaces = ['--background', '--card', '--popover', '--muted', '--secondary', '--accent', '--sidebar']

describe('theme contrast (specs/019 contracts/ui.md)', () => {
  describe.each(bothThemes)('%s', (theme) => {
    it.each(['--background', '--muted', '--sidebar'])('--muted-foreground on %s ≥ 4.5:1', (surface) => {
      expect(contrast(theme, '--muted-foreground', surface)).toBeGreaterThanOrEqual(4.5)
    })

    it.each(surfaces)('--foreground on %s ≥ 4.5:1', (surface) => {
      expect(contrast(theme, '--foreground', surface)).toBeGreaterThanOrEqual(4.5)
    })

    it.each(['--background', '--muted'])('--ring on %s ≥ 3:1', (surface) => {
      expect(contrast(theme, '--ring', surface)).toBeGreaterThanOrEqual(3)
    })

    it('--brand-foreground on --brand ≥ 4.5:1', () => {
      expect(contrast(theme, '--brand-foreground', '--brand')).toBeGreaterThanOrEqual(4.5)
    })

    it('primary, ring and sidebar primary read from the brand pair', () => {
      for (const token of ['--primary', '--ring', '--sidebar-primary']) {
        expect(resolve(theme, token)).toBe(resolve(theme, '--brand'))
      }
      for (const token of ['--primary-foreground', '--sidebar-primary-foreground']) {
        expect(resolve(theme, token)).toBe(resolve(theme, '--brand-foreground'))
      }
    })
  })

  it('the default brand pair is the contract’s neutral one', () => {
    expect(resolve('light', '--brand')).toBe('oklch(0.205 0 0)')
    expect(resolve('light', '--brand-foreground')).toBe('oklch(0.985 0 0)')
    expect(resolve('dark', '--brand')).toBe('oklch(0.922 0 0)')
    expect(resolve('dark', '--brand-foreground')).toBe('oklch(0.205 0 0)')
  })

  // The measured values recorded in DESIGN.md and contracts/ui.md, so those tables stay true.
  it.each<[Theme, string, string, number]>([
    ['light', '--muted-foreground', '--background', 6.0],
    ['light', '--muted-foreground', '--muted', 5.5],
    ['light', '--muted-foreground', '--sidebar', 5.75],
    ['dark', '--muted-foreground', '--background', 7.63],
    ['dark', '--muted-foreground', '--muted', 5.83],
    ['dark', '--muted-foreground', '--sidebar', 6.91],
    ['light', '--ring', '--background', 17.91],
    ['light', '--ring', '--muted', 16.42],
    ['dark', '--ring', '--background', 15.72],
    ['dark', '--ring', '--muted', 12.0],
    ['light', '--foreground', '--muted', 18.15],
    ['dark', '--foreground', '--muted', 14.48],
    ['light', '--brand-foreground', '--brand', 17.16],
    ['dark', '--brand-foreground', '--brand', 14.22],
  ])('%s %s on %s measures %s:1', (theme, foreground, background, ratio) => {
    expect(contrast(theme, foreground, background)).toBeCloseTo(ratio, 1)
  })
})

describe('high contrast (specs/020 contracts/ui.md "High contrast")', () => {
  it('raises only the muted text and border tokens', () => {
    expect(resolve('light-high', '--muted-foreground')).toBe('oklch(0.42 0 0)')
    expect(resolve('dark-high', '--muted-foreground')).toBe('oklch(0.8 0 0)')
    for (const token of ['--border', '--input', '--sidebar-border']) {
      expect(resolve('light-high', token)).toBe('oklch(0.62 0 0)')
      expect(resolve('dark-high', token)).toBe('oklch(0.56 0 0)')
    }
    for (const token of ['--background', '--muted', '--sidebar', '--foreground', '--ring']) {
      expect(resolve('light-high', token)).toBe(resolve('light', token))
      expect(resolve('dark-high', token)).toBe(resolve('dark', token))
    }
  })

  // The table in contracts/ui.md (measured in T021).
  it.each<[Theme, string, string, number]>([
    ['light-high', '--muted-foreground', '--background', 8.46],
    ['light-high', '--muted-foreground', '--muted', 7.76],
    ['light-high', '--muted-foreground', '--sidebar', 8.1],
    ['light-high', '--border', '--background', 3.64],
    ['light-high', '--border', '--muted', 3.34],
    ['light-high', '--border', '--sidebar', 3.49],
    ['light-high', '--input', '--background', 3.64],
    ['dark-high', '--muted-foreground', '--background', 10.59],
    ['dark-high', '--muted-foreground', '--muted', 8.09],
    ['dark-high', '--muted-foreground', '--sidebar', 9.59],
    ['dark-high', '--border', '--background', 4.25],
    ['dark-high', '--border', '--muted', 3.25],
    ['dark-high', '--border', '--sidebar', 3.85],
    ['dark-high', '--input', '--background', 4.25],
  ])('%s %s on %s measures %s:1', (theme, foreground, background, ratio) => {
    expect(contrast(theme, foreground, background)).toBeCloseTo(ratio, 1)
  })

  describe.each<Theme>(['light-high', 'dark-high'])('%s', (theme) => {
    it.each(['--background', '--muted', '--sidebar'])('--muted-foreground on %s ≥ 4.5:1 and above standard', (surface) => {
      const standard = theme === 'light-high' ? 'light' : 'dark'
      expect(contrast(theme, '--muted-foreground', surface)).toBeGreaterThanOrEqual(4.5)
      expect(contrast(theme, '--muted-foreground', surface)).toBeGreaterThan(
        contrast(standard, '--muted-foreground', surface),
      )
    })

    it.each(['--background', '--muted', '--sidebar'])('--border and --input on %s ≥ 3:1', (surface) => {
      expect(contrast(theme, '--border', surface)).toBeGreaterThanOrEqual(3)
      expect(contrast(theme, '--input', surface)).toBeGreaterThanOrEqual(3)
      expect(contrast(theme, '--sidebar-border', surface)).toBeGreaterThanOrEqual(3)
    })
  })
})

describe('reduced motion (specs/019 R16, 020 R11)', () => {
  it('turns every transition and animation off when the system or the preference asks for less motion', () => {
    const variantStart = css.indexOf('@custom-variant reduced-motion {')
    expect(variantStart).toBeGreaterThan(-1)
    const variant = css.slice(variantStart, css.indexOf('\n}', variantStart))
    expect(variant).toContain('@media (prefers-reduced-motion: reduce)')
    expect(variant).toContain('&:where([data-motion=always])')

    const start = css.indexOf('@variant reduced-motion {')
    expect(start).toBeGreaterThan(-1)
    const block = css.slice(start, css.indexOf('}', start))
    expect(block).toMatch(/&,\s*\*,\s*\*::before,\s*\*::after\s*\{/)
    expect(block).toMatch(/transition-duration:\s*0\.01ms\s*!important/)
    expect(block).toMatch(/animation-duration:\s*0\.01ms\s*!important/)
    expect(block).toMatch(/animation-iteration-count:\s*1\s*!important/)
    expect(block).toMatch(/scroll-behavior:\s*auto\s*!important/)
  })
})
