/**
 * Fonts a language needs beyond Geist, loaded only when that language is chosen. Most scripts fall
 * through to the system's own font; Arabic gets Noto Sans Arabic, whose files would otherwise weigh
 * on every other language.
 */
const fontFamilies: Readonly<Record<string, { load: () => Promise<unknown>; family: string; sample: string }>> = {
  ar: {
    load: () => import('@fontsource-variable/noto-sans-arabic'),
    family: 'Noto Sans Arabic Variable',
    sample: 'ابجد',
  },
}

/**
 * Registers the language's font and fetches its files before the switch, so the text is laid out once
 * in the right font instead of in a fallback first. A font that fails to load is logged, and the
 * language still switches with the fallback fonts.
 */
export async function loadFontFor(code: string): Promise<void> {
  const font = fontFamilies[code]
  if (!font) return
  try {
    await font.load()
    await document.fonts.load(`1em "${font.family}"`, font.sample)
  } catch (err: unknown) {
    console.error(`Couldn't load the ${code} font; using the fallback fonts`, err)
  }
}
