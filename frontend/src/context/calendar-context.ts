/**
 * The person's calendars across their sources, and the right sheet that shows them.
 * `CalendarProvider` (components/calendar/calendar-provider.tsx) holds both for the signed-in app,
 * so the sheet, the expanded page, the reminders and Settings share one copy.
 */
import { createContext, useContext } from 'react'
import type { CalendarOwner } from '@eigenpost/api'
import type {
  Calendar,
  CalendarLink,
  CalendarSubscription,
  CalendarSync,
  CalendarUnavailableReason,
} from '@eigenpost/api/types'
import type { SourceEvent, SourceKind } from '@/lib/calendar-dates'

/** Where calendars come from: a mail account, a calendar account linked without mail, or a
 * subscription to a calendar link. Each has an id distinct across kinds, which the hidden and default
 * calendar preferences are keyed by. */
export interface CalendarSource {
  kind: SourceKind
  id: string
  /** An account's or link's address; a subscription's name. */
  name: string
  /** `unavailable`: no calendars to show, for `reason`. */
  status: 'loading' | 'ready' | 'unavailable' | 'error'
  /** Why `unavailable`: the account's answer, or `needs_password` for a link whose password stopped
   * working. */
  reason: CalendarUnavailableReason | 'needs_password' | null
  /** A subscription has one, itself: read-only, its id the subscription's. */
  calendars: Calendar[]
  /** What a phone's calendar app needs; `null` until the source answers with calendars. */
  sync: CalendarSync | null
  /** The Apple profile and Android link are offered. */
  phoneSetup: boolean
  /** `google`: calendars can't be created, renamed, recoloured or deleted here. */
  managed: 'google' | null
  /** A link's record; `null` for other kinds. */
  link: CalendarLink | null
  /** A subscription's record; `null` for other kinds. */
  subscription: CalendarSubscription | null
}

/** Where a source's calendar and event routes are: accounts and links answer the same routes. */
export function ownerOf(source: { kind: SourceKind; id: string }): CalendarOwner {
  return source.kind === 'link' ? { linkId: source.id } : source.id
}

/** What the event editor opens on: an occurrence, or a new event's times. */
export type EditorRequest =
  | { kind: 'edit'; event: SourceEvent }
  | { kind: 'new'; start: Date; end: Date; allDay: boolean }

export interface CalendarValue {
  /** Mail accounts in the sidebar's order, then links in the order linked, then subscriptions. */
  sources: CalendarSource[]
  /** The links and subscriptions lists have answered (or failed), so their counts are known. */
  extrasLoaded: boolean
  /** Every source answered that it has no calendars. */
  unavailable: boolean
  calendarOf: (sourceId: string, calendarId: string) => Calendar | undefined
  /** Asks a failed source again. */
  retrySource: (sourceId: string) => void
  /** Changes a source's list after a calendar was added, renamed, recoloured or deleted here, so
   * every view shows it without asking the server again. */
  updateCalendars: (sourceId: string, change: (calendars: Calendar[]) => Calendar[]) => void
  /** A link was added or its password changed: it joins or replaces the list, and its calendars load. */
  linkSaved: (link: CalendarLink) => void
  /** A subscription was added or changed. */
  subscriptionSaved: (subscription: CalendarSubscription) => void
  /** A link or subscription was removed. */
  sourceRemoved: (sourceId: string) => void
  /** Grows after every change, so event lists and reminders load again. */
  version: number
  /** Says an event was created, changed or deleted. */
  eventsChanged: () => void
  openEditor: (request: EditorRequest) => void
}

export const CalendarContext = createContext<CalendarValue | null>(null)

export function useCalendar(): CalendarValue {
  const value = useContext(CalendarContext)
  if (value === null) throw new Error('useCalendar must be used within a CalendarProvider')
  return value
}

export interface SheetValue {
  /** Open in this tab. */
  open: boolean
  setOpen: (open: boolean) => void
  toggle: () => void
}

export const SheetContext = createContext<SheetValue | null>(null)

/** The sheet's state, or `null` outside the signed-in app (components rendered alone). */
export function useSheet(): SheetValue | null {
  return useContext(SheetContext)
}
