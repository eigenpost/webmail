/** Names browsers hold from before the rename: changing one loses what was saved under it. */
import { describe, expect, it } from 'vitest'
import { LANGUAGE_KEY, THEME_KEY } from '@/device-prefs'
import { REMEMBERED_KEY } from '@/sections/import-section'
import { SKIPPED_STEPS_KEY } from '@/sections/overview-section'

describe('stored names', () => {
  it('keeps browser storage keys', () => {
    expect(THEME_KEY).toBe('imapio-theme')
    expect(LANGUAGE_KEY).toBe('imapio-admin-language')
    expect(REMEMBERED_KEY).toBe('imapio-admin-import:')
    expect(SKIPPED_STEPS_KEY).toBe('imapio-admin-skipped-steps')
  })
})
