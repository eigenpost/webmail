/**
 * The person's calendars across their accounts, and the right sheet that shows them.
 * `CalendarProvider` (components/calendar/calendar-provider.tsx) holds both for the signed-in app,
 * so the sheet, the expanded page and the reminders share one copy.
 */
import { createContext, useContext } from 'react'
import type { Calendar } from '@imapio/api/types'
import type { AccountEvent } from '@/lib/calendar-dates'

export interface AccountCalendars {
  accountId: string
  /** The account's address, for headings and errors. */
  address: string
  /** `unavailable`: the account has no calendar server. */
  status: 'loading' | 'ready' | 'unavailable' | 'error'
  calendars: Calendar[]
}

/** What the event editor opens on: an occurrence, or a new event's times. */
export type EditorRequest =
  | { kind: 'edit'; event: AccountEvent }
  | { kind: 'new'; start: Date; end: Date; allDay: boolean }

export interface CalendarValue {
  accounts: AccountCalendars[]
  /** Every account answered that it has no calendar server. */
  unavailable: boolean
  /** `accountId/calendarId` of each hidden calendar. */
  hidden: ReadonlySet<string>
  setHidden: (accountId: string, calendarId: string, hidden: boolean) => void
  calendarOf: (accountId: string, calendarId: string) => Calendar | undefined
  /** Asks a failed account again. */
  retryAccount: (accountId: string) => void
  createCalendar: (accountId: string, input: { name: string; color: string }) => Promise<void>
  updateCalendar: (accountId: string, calendarId: string, input: { name: string; color: string }) => Promise<void>
  deleteCalendar: (accountId: string, calendarId: string) => Promise<void>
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
