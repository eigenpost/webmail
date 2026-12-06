/**
 * The signed-in app's calendars and right sheet. Each source's calendars load once at start (the
 * sheet's tab needs to know whether any has calendars): every mail account's, the linked calendar
 * accounts' and the subscriptions. Events load where they are shown (`use-calendar-events.ts`). The
 * event editor and the reminders live here, so the sheet, the expanded page and a reminder's Open
 * all reach the same editor.
 */
import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import type { CalendarOwner } from '@eigenpost/api'
import type {
  AccountListItem,
  Calendar,
  CalendarLink,
  CalendarSubscription,
  CalendarSync,
  CalendarUnavailableReason,
} from '@eigenpost/api/types'
import {
  CalendarContext,
  SheetContext,
  type CalendarSource,
  type CalendarValue,
  type EditorRequest,
  type SheetValue,
} from '@/context/calendar-context'
import { useAccounts } from '@/hooks/use-accounts'
import { useSession } from '@/hooks/use-session'
import { accountAddress } from '@/lib/account-address'
import { ApiError, listCalendarLinks, listCalendars, listCalendarSubscriptions } from '@/lib/api'
import { EventEditor } from './event-editor'
import { Reminders } from './reminders'
import { withViewTransition } from '@eigenpost/ui/lib/view-transition'

export const SHEET_KEY = 'imapio-sheet' // Stored name, kept from before the rename.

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

/** What an account or link answered about its calendars. */
interface Loaded {
  status: CalendarSource['status']
  reason: CalendarUnavailableReason | null
  calendars: Calendar[]
  sync: CalendarSync | null
  phoneSetup: boolean
  managed: 'google' | null
}

const LOADING: Loaded = { status: 'loading', reason: null, calendars: [], sync: null, phoneSetup: false, managed: null }

function ownerId(owner: CalendarOwner): string {
  return typeof owner === 'string' ? owner : owner.linkId
}

/** A subscription drawn as a source with one read-only calendar: itself. */
function subscriptionCalendar(subscription: CalendarSubscription): Calendar {
  return { id: subscription.id, accountId: subscription.id, name: subscription.name, color: subscription.color, readOnly: true }
}

export function CalendarProvider({ remind, children }: { remind: boolean; children: ReactNode }) {
  const { session } = useSession()
  const userId = session.status === 'authenticated' ? session.userId : null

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
  const [links, setLinks] = useState<CalendarLink[] | null>(null)
  const [subscriptions, setSubscriptions] = useState<CalendarSubscription[] | null>(null)
  const [loaded, setLoaded] = useState<Record<string, Loaded>>({})
  const asked = useRef(new Set<string>())
  const [version, setVersion] = useState(0)
  const [editor, setEditor] = useState<EditorRequest | null>(null)

  const load = useCallback((owner: CalendarOwner) => {
    const id = ownerId(owner)
    asked.current.add(id)
    setLoaded((prev) => ({ ...prev, [id]: { ...(prev[id] ?? LOADING), status: 'loading' } }))
    const ask = async () => {
      try {
        const response = await listCalendars(owner)
        setLoaded((prev) => ({
          ...prev,
          [id]: response.available
            ? {
                status: 'ready',
                reason: null,
                calendars: response.calendars,
                sync: response.sync,
                phoneSetup: response.phoneSetup === true,
                managed: response.managed ?? null,
              }
            : { ...LOADING, status: 'unavailable', reason: response.reason },
        }))
      } catch (err) {
        // A link whose password stopped working says so on its block, with a way to enter it again.
        if (typeof owner !== 'string' && err instanceof ApiError && err.code === 'link_needs_password') {
          setLinks((prev) => prev?.map((link) => (link.id === id ? { ...link, status: 'needs_password' } : link)) ?? prev)
          setLoaded((prev) => ({ ...prev, [id]: LOADING }))
          return
        }
        console.warn('Loading the calendars failed', err)
        setLoaded((prev) => ({ ...prev, [id]: { ...(prev[id] ?? LOADING), status: 'error' } }))
      }
    }
    void ask()
  }, [])

  const updateCalendars = useCallback((sourceId: string, change: (calendars: Calendar[]) => Calendar[]) => {
    setLoaded((prev) => {
      const current = prev[sourceId]
      if (current === undefined) return prev
      return { ...prev, [sourceId]: { ...current, calendars: change(current.calendars) } }
    })
  }, [])

  // Declared before the loading effects, so a new user's sources are asked for afresh.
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

  // The links and subscriptions, once per signed-in user.
  useEffect(() => {
    if (userId === null) return
    let current = true
    listCalendarLinks()
      .then((list) => {
        if (current) setLinks(list)
      })
      .catch((err: unknown) => {
        console.warn('Loading the linked calendars failed', err)
        if (current) setLinks([])
      })
    listCalendarSubscriptions()
      .then((list) => {
        if (current) setSubscriptions(list)
      })
      .catch((err: unknown) => {
        console.warn('Loading the calendar subscriptions failed', err)
        if (current) setSubscriptions([])
      })
    return () => {
      current = false
    }
  }, [userId])

  // Each working link's calendars, once; one whose password stopped working waits for a new one.
  useEffect(() => {
    if (links === null) return
    for (const link of links) {
      if (link.status === 'ok' && !asked.current.has(link.id)) load({ linkId: link.id })
    }
  }, [links, load])

  // Another person signing in on this tab starts from nothing.
  const [shownUser, setShownUser] = useState(userId)
  if (shownUser !== userId) {
    setShownUser(userId)
    setAccountList(null)
    setLinks(null)
    setSubscriptions(null)
    setLoaded({})
    setEditor(null)
  }

  const linkSaved = useCallback((link: CalendarLink) => {
    setLinks((prev) => {
      const list = prev ?? []
      return list.some((entry) => entry.id === link.id) ? list.map((entry) => (entry.id === link.id ? link : entry)) : [...list, link]
    })
    // A new password: its calendars load again from the start.
    asked.current.delete(link.id)
  }, [])

  const subscriptionSaved = useCallback((subscription: CalendarSubscription) => {
    setSubscriptions((prev) => {
      const list = prev ?? []
      return list.some((entry) => entry.id === subscription.id)
        ? list.map((entry) => (entry.id === subscription.id ? subscription : entry))
        : [...list, subscription]
    })
  }, [])

  const sourceRemoved = useCallback((sourceId: string) => {
    setLinks((prev) => prev?.filter((link) => link.id !== sourceId) ?? prev)
    setSubscriptions((prev) => prev?.filter((subscription) => subscription.id !== sourceId) ?? prev)
    setLoaded((prev) => {
      const next = { ...prev }
      delete next[sourceId]
      return next
    })
    asked.current.delete(sourceId)
  }, [])

  const sources = useMemo<CalendarSource[]>(() => {
    const fromLoaded = (id: string) => loaded[id] ?? LOADING
    const accounts = (accountList ?? []).map(
      (account): CalendarSource => ({
        kind: 'account',
        id: account.id,
        name: accountAddress(account),
        ...fromLoaded(account.id),
        link: null,
        subscription: null,
      }),
    )
    const linked = (links ?? []).map(
      (link): CalendarSource =>
        link.status === 'needs_password'
          ? { ...LOADING, kind: 'link', id: link.id, name: link.address, status: 'unavailable', reason: 'needs_password', link, subscription: null }
          : { kind: 'link', id: link.id, name: link.address, ...fromLoaded(link.id), link, subscription: null },
    )
    const subscribed = (subscriptions ?? []).map(
      (subscription): CalendarSource => ({
        ...LOADING,
        kind: 'subscription',
        id: subscription.id,
        name: subscription.name,
        status: 'ready',
        calendars: [subscriptionCalendar(subscription)],
        link: null,
        subscription,
      }),
    )
    return [...accounts, ...linked, ...subscribed]
  }, [accountList, links, subscriptions, loaded])

  const retrySource = useCallback(
    (sourceId: string) => {
      const link = links?.find((entry) => entry.id === sourceId)
      load(link === undefined ? sourceId : { linkId: link.id })
    },
    [links, load],
  )

  const value = useMemo<CalendarValue>(
    () => ({
      sources,
      extrasLoaded: links !== null && subscriptions !== null,
      unavailable: sources.length > 0 && sources.every((source) => source.status === 'unavailable'),
      calendarOf: (sourceId, calendarId) =>
        sources.find((source) => source.id === sourceId)?.calendars.find((calendar) => calendar.id === calendarId),
      retrySource,
      updateCalendars,
      linkSaved,
      subscriptionSaved,
      sourceRemoved,
      version,
      eventsChanged: () => setVersion((v) => v + 1),
      openEditor: setEditor,
    }),
    [sources, links, subscriptions, retrySource, updateCalendars, linkSaved, subscriptionSaved, sourceRemoved, version],
  )

  return (
    <SheetContext value={sheet}>
      <CalendarContext value={value}>
        {userId !== null && <AccountsWatcher key={`accounts-${userId}`} onAccounts={setAccountList} />}
        {userId !== null && remind && <Reminders key={`reminders-${userId}`} />}
        {children}
        {editor !== null && <EventEditor request={editor} onClose={() => setEditor(null)} />}
      </CalendarContext>
    </SheetContext>
  )
}
