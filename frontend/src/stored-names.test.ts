/** Names browsers and mail already hold from before the rename: changing one loses what was saved under it. */
import { describe, expect, it } from 'vitest'
import { SHEET_KEY } from '@/components/calendar/calendar-provider'
import { LAST_CALENDAR_KEY } from '@/components/calendar/event-editor'
import { SHOWN_KEY } from '@/components/calendar/reminders'
import { QUOTE_CLASS, QUOTE_PLACEHOLDER_ATTR } from '@/components/compose/quote-context'
import { OWN_SCRIPT, RULE_DRAG_TYPE } from '@/components/filters-panel'
import { FOLDER_DRAG_TYPE, MESSAGES_DRAG_TYPE } from '@/lib/drag'
import { SIGNATURE_CLASS } from '@/lib/html-to-text'
import { DATABASE_PREFIX } from '@/lib/mail-cache/db'
import { OPENED_KEY } from '@/lib/opened-uidvalidity'
import { LEGACY_THEME_KEY, LOCAL_KEY } from '@/lib/preferences'
import { PUSH_DATABASE } from '@/lib/push-target'
import { SHELL_STORE_PREFIX } from '@/sw/routes'

describe('stored names', () => {
  it('keeps browser storage keys', () => {
    expect(LOCAL_KEY).toBe('imapio-preferences')
    expect(LEGACY_THEME_KEY).toBe('imapio-theme')
    expect(SHOWN_KEY).toBe('imapio-reminded')
    expect(SHEET_KEY).toBe('imapio-sheet')
    expect(LAST_CALENDAR_KEY).toBe('imapio-last-calendar')
    expect(OPENED_KEY).toBe('imapio-opened-uidvalidity')
  })

  it('keeps IndexedDB databases and service worker stores', () => {
    expect(DATABASE_PREFIX).toBe('imapio-cache-')
    expect(PUSH_DATABASE).toBe('imapio-push')
    expect(SHELL_STORE_PREFIX).toBe('imapio-shell-')
  })

  it('keeps the marks in sent mail and drafts', () => {
    expect(QUOTE_CLASS).toBe('imapio-quote')
    expect(QUOTE_PLACEHOLDER_ATTR).toBe('data-imapio-quote')
    expect(SIGNATURE_CLASS).toBe('imapio-signature')
  })

  it('keeps the filter script name on the mail server', () => {
    expect(OWN_SCRIPT).toBe('imapio')
  })

  it('keeps drag types', () => {
    expect(MESSAGES_DRAG_TYPE).toBe('application/x-imapio-messages')
    expect(FOLDER_DRAG_TYPE).toBe('application/x-imapio-folder')
    expect(RULE_DRAG_TYPE).toBe('application/x-imapio-filter-rule')
  })
})
