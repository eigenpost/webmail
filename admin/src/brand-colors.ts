import type { CSSProperties } from 'react'

/** The brand accent: what counts as one, and the text colour that reads on it. */

export const HEX = /^#[0-9a-f]{6}$/i

/** Black or white text on `hex`, whichever reads better (WCAG relative luminance). */
export function textOn(hex: string): string {
  const channel = (offset: number) => {
    const value = parseInt(hex.slice(offset, offset + 2), 16) / 255
    return value <= 0.03928 ? value / 12.92 : ((value + 0.055) / 1.055) ** 2.4
  }
  const luminance = 0.2126 * channel(1) + 0.7152 * channel(3) + 0.0722 * channel(5)
  return (luminance + 0.05) / 0.05 >= 1.05 / (luminance + 0.05) ? '#000000' : '#ffffff'
}

/** The accent as the theme's own variables; without a valid one the theme keeps its own, as the sign-in screen would. */
export function accentStyle(accent: string): CSSProperties {
  const value = accent.trim()
  return (HEX.test(value) ? { '--primary': value, '--primary-foreground': textOn(value), '--ring': value } : {}) as CSSProperties
}

function luminance(hex: string): number {
  const channel = (offset: number) => {
    const value = parseInt(hex.slice(offset, offset + 2), 16) / 255
    return value <= 0.03928 ? value / 12.92 : ((value + 0.055) / 1.055) ** 2.4
  }
  return 0.2126 * channel(1) + 0.7152 * channel(3) + 0.0722 * channel(5)
}

/** The WCAG contrast ratio of two `#rrggbb` colours. */
export function contrast(a: string, b: string): number {
  const [high, low] = [luminance(a), luminance(b)].sort((x, y) => y - x) as [number, number]
  return (high + 0.05) / (low + 0.05)
}

/** Body text must read at this ratio on its page, as the server checks it. */
export const MIN_TEXT_CONTRAST = 4.5

/** An accent is used in a mode only when it stands out this much from the page, as the server decides. */
export const MIN_ACCENT_CONTRAST = 3

export type BrandMode = 'light' | 'dark'

/** Each mode's default colours, as hex, for the preview and the checks. */
export const DEFAULT_SURFACES: Record<BrandMode, Required<Record<'background' | 'card' | 'sidebar' | 'muted' | 'highlight' | 'foreground' | 'mutedForeground' | 'sidebarForeground' | 'border' | 'input', string>>> = {
  light: {
    background: '#ffffff',
    card: '#ffffff',
    sidebar: '#fafafa',
    muted: '#f5f5f5',
    highlight: '#171717',
    foreground: '#0a0a0a',
    mutedForeground: '#737373',
    sidebarForeground: '#0a0a0a',
    border: '#e5e5e5',
    input: '#e5e5e5',
  },
  dark: {
    background: '#0a0a0a',
    card: '#171717',
    sidebar: '#171717',
    muted: '#262626',
    highlight: '#e5e5e5',
    foreground: '#fafafa',
    mutedForeground: '#a1a1a1',
    sidebarForeground: '#fafafa',
    border: '#2e2e2e',
    input: '#3a3a3a',
  },
}
