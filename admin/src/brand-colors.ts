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
