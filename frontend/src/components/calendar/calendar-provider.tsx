/**
 * The signed-in app's calendars and right sheet. Each account's calendars load once at start (the
 * sheet's tab needs to know whether any account has a calendar server); events load where they are
 * shown (`use-calendar-events.ts`). The event editor and the reminders live here, so the sheet, the
 * expanded page and a reminder's Open all reach the same editor.
 */
import { useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import type { AccountListItem, Calendar } from '@imapio/api/types'
import {
  CalendarContext,
  SheetContext,
  type AccountCalendars,
  type CalendarValue,
  type EditorRequest,
  type SheetValue,
} from '@/context/calendar-context'
import { PreferencesContext } from '@/context/preferences-context'
import { useAccounts } from '@/hooks/use-accounts'
import { useSession } from '@/hooks/use-session'
import { accountAddress } from '@/lib/account-address'
import {
  createCalendar as apiCreateCalendar,
  deleteCalendar as apiDeleteCalendar,
  listCalendars,
  updateCalendar as apiUpdateCalendar,
} from '@/lib/api'
import { calendarKey } from '@/lib/calendar-dates'
import { HIDDEN_CALENDARS_MAX, preferenceOf } from '@/lib/preferences'
import { EventEditor } from './event-editor'
import { Reminders } from './reminders'
import { withViewTransition } from '@imapio/ui/lib/view-transition'

const SHEET_KEY = 'imapio-sheet'
const NONE_HIDDEN: readonly string[] = []

function readSheetOpen(): boolean {
  try {
    return window.sessionStorage.getItem(SHEET_KEY) === 'calendar'
  } catch (err) {
    console.warn('Reading the sheet state failed', err)
    return false
  }
}

function storeSheetOpen(open: boolean) {
  try {
    if (open) window.sessionStorage.setItem(SHEET_KEY, 'calendar')
    else window.sessionStorage.removeItem(SHEET_KEY)
  } catch (err) {
    // The sheet still opens and closes; only a reload forgets it.
    console.warn('Saving the sheet state failed', err)
  }
}

/** Hands the account list up; mounted per signed-in user so the list is fetched for them alone. */
function AccountsWatcher({ onAccounts }: { onAccounts: (accounts: AccountListItem[]) => void }) {
  const { data } = useAccounts()
  useEffect(() => {
    if (data !== null) onAccounts(data)
  }, [data, onAccounts])
  return null
}

export function CalendarProvider({ remind, children }: { remind: boolean; children: ReactNode }) {
  const { session } = useSession()
  const userId = session.status === 'authenticated' ? session.userId : null
  const preferences = useContext(PreferencesContext)

  const [sheetOpen, setSheetOpenState] = useState(readSheetOpen)
  const setSheetOpen = useCallback((open: boolean) => {
    storeSheetOpen(open)
    // Beside the mail it slides in as a view transition; below 1024 px it is a Sheet with its own.
    if (window.matchMedia('(min-width: 1024px)').matches) withViewTransition(() => setSheetOpenState(open))
    else setSheetOpenState(open)
  }, [])
  const sheet = useMemo<SheetValue>(
    () => ({
      open: sheetOpen,
      setOpen: setSheetOpen,
      toggle: () => setSheetOpen(!readSheetOpen()),
    }),
    [sheetOpen, setSheetOpen],
  )

  const [accountList, setAccountList] = useState<AccountListItem[] | null>(null)
  const [loaded, setLoaded] = useState<Record<string, Omit<AccountCalendars, 'accountId' | 'address'>>>({})
  const asked = useRef(new Set<string>())
  const [version, setVersion] = useState(0)
  const [editor, setEditor] = useState<EditorRequest | null>(null)

  const load = useCallback((accountId: string) => {
    asked.current.add(accountId)
    setLoaded((prev) => ({ ...prev, [accountId]: { status: 'loading', calendars: prev[accountId]?.calendars ?? [] } }))
    const ask = async () => {
      try {
        const response = await listCalendars(accountId)
        setLoaded((prev) => ({
          ...prev,
          [accountId]: response.available
            ? { status: 'ready', calendars: response.calendars }
            : { status: 'unavailable', calendars: [] },
        }))
      } catch (err) {
        console.warn('Loading the calendars failed', err)
        setLoaded((prev) => ({ ...prev, [accountId]: { status: 'error', calendars: prev[accountId]?.calendars ?? [] } }))
      }
    }
    void ask()
  }, [])

  // Declared before the loading effect, so a new user's accounts are asked for afresh.
  useEffect(() => {
    asked.current = new Set()
  }, [userId])

  // Each account's calendars, once; a new account loads when it appears.
  useEffect(() => {
    if (accountList === null) return
    for (const account of accountList) {
      if (!asked.current.has(account.id)) load(account.id)
    }
  }, [accountList, load])

  // Another person signing in on this tab starts from nothing.
  const [shownUser, setShownUser] = useState(userId)
  if (shownUser !== userId) {
    setShownUser(userId)
    setAccountList(null)
    setLoaded({})
    setEditor(null)
  }

  const accounts = useMemo<AccountCalendars[]>(
    () =>
      (accountList ?? []).map((account) => ({
        accountId: account.id,
        address: accountAddress(account),
        status: loaded[account.id]?.status ?? 'loading',
        calendars: loaded[account.id]?.calendars ?? [],
      })),
    [accountList, loaded],
  )

  const hiddenList = preferences === null ? NONE_HIDDEN : preferenceOf(preferences.preferences, 'hiddenCalendars')
  const hidden = useMemo(() => new Set(hiddenList), [hiddenList])
  const setPreference = preferences?.setPreference

  const setHidden = useCallback(
    (accountId: string, calendarId: string, hide: boolean) => {
      const key = calendarKey(accountId, calendarId)
      const rest = hiddenList.filter((entry) => entry !== key)
      const next = hide ? [...rest, key].slice(-HIDDEN_CALENDARS_MAX) : rest
      setPreference?.('hiddenCalendars', next.length === 0 ? null : next)
    },
    [hiddenList, setPreference],
  )

  const replaceCalendars = useCallback((accountId: string, change: (calendars: Calendar[]) => Calendar[]) => {
    setLoaded((prev) => {
      const entry = prev[accountId]
      if (entry === undefined) return prev
      return { ...prev, [accountId]: { ...entry, calendars: change(entry.calendars) } }
    })
  }, [])

  const value = useMemo<CalendarValue>(
    () => ({
      accounts,
      unavailable: accounts.length > 0 && accounts.every((account) => account.status === 'unavailable'),
      hidden,
      setHidden,
      calendarOf: (accountId, calendarId) =>
        loaded[accountId]?.calendars.find((calendar) => calendar.id === calendarId),
      retryAccount: load,
      createCalendar: async (accountId, input) => {
        const created = await apiCreateCalendar(accountId, input)
        replaceCalendars(accountId, (calendars) => [...calendars, created])
      },
      updateCalendar: async (accountId, calendarId, input) => {
        const updated = await apiUpdateCalendar(accountId, calendarId, input)
        replaceCalendars(accountId, (calendars) => calendars.map((calendar) => (calendar.id === calendarId ? updated : calendar)))
        setVersion((v) => v + 1)
      },
      deleteCalendar: async (accountId, calendarId) => {
        await apiDeleteCalendar(accountId, calendarId)
        replaceCalendars(accountId, (calendars) => calendars.filter((calendar) => calendar.id !== calendarId))
        setVersion((v) => v + 1)
      },
      version,
      eventsChanged: () => setVersion((v) => v + 1),
      openEditor: setEditor,
    }),
    [accounts, hidden, setHidden, loaded, load, replaceCalendars, version],
  )

  return (
    <SheetContext value={sheet}>
      <CalendarContext value={value}>
        {userId !== null && <AccountsWatcher key={userId} onAccounts={setAccountList} />}
        {userId !== null && remind && <Reminders key={userId} />}
        {children}
        {editor !== null && <EventEditor request={editor} onClose={() => setEditor(null)} />}
      </CalendarContext>
    </SheetContext>
  )
}
