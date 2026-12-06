/**
 * The occurrences between two times across every account with calendars, merged and sorted, less
 * those in calendars the person hid. Each account is asked on its own and shows as it answers; one that fails is
 * listed in `failed` while the others still show. Loads again when the range or `version` changes.
 */
import { useCallback, useEffect, useMemo, useState } from 'react'
import { useHiddenCalendar } from '@/components/calendar/calendar-hooks'
import { useCalendar } from '@/context/calendar-context'
import { listEvents } from '@/lib/api'
import { addDays, compareEvents, type AccountEvent } from '@/lib/calendar-dates'

/** The server answers at most 62 days at a time. */
const MAX_DAYS = 62

interface AccountResult {
  /** What the range was when these were asked for. */
  range: string
  events: AccountEvent[]
  failed: boolean
}

export interface CalendarEvents {
  events: AccountEvent[]
  /** No account has answered for this range yet. */
  loading: boolean
  /** Accounts whose calendar server didn't answer. */
  failed: { accountId: string; address: string }[]
  retry: (accountId: string) => void
}

/** `from`–`to` cut into spans the server accepts. */
function spans(from: Date, to: Date): { from: Date; to: Date }[] {
  const result: { from: Date; to: Date }[] = []
  let start = from
  while (start < to) {
    const limit = addDays(start, MAX_DAYS)
    const end = limit < to ? limit : to
    result.push({ from: start, to: end })
    start = end
  }
  return result
}

export function useCalendarEvents(from: Date, to: Date, enabled = true): CalendarEvents {
  const { accounts, version } = useCalendar()
  const hidden = useHiddenCalendar()
  const [results, setResults] = useState<Record<string, AccountResult>>({})
  const [retries, setRetries] = useState<Record<string, number>>({})
  const range = `${from.toISOString()}|${to.toISOString()}|${version}`
  const ready = accounts.filter((account) => account.status === 'ready')
  const readyIds = ready.map((account) => account.accountId).join(',')

  useEffect(() => {
    if (!enabled || readyIds === '') return
    const controller = new AbortController()
    const [fromText, toText] = range.split('|')
    const start = new Date(fromText)
    const end = new Date(toText)
    for (const accountId of readyIds.split(',')) {
      const ask = async () => {
        try {
          const parts = await Promise.all(
            spans(start, end).map((span) =>
              listEvents(accountId, { from: span.from.toISOString(), to: span.to.toISOString() }, { signal: controller.signal }),
            ),
          )
          // An occurrence across two spans comes back twice.
          const seen = new Set<string>()
          const events: AccountEvent[] = []
          for (const event of parts.flat()) {
            const key = `${event.eventId}|${event.occurrence ?? ''}`
            if (seen.has(key)) continue
            seen.add(key)
            events.push({ ...event, accountId })
          }
          setResults((prev) => ({ ...prev, [accountId]: { range, events, failed: false } }))
        } catch (err) {
          if (controller.signal.aborted) return
          console.warn('Loading the events failed', err)
          setResults((prev) => ({ ...prev, [accountId]: { range, events: [], failed: true } }))
        }
      }
      void ask()
    }
    return () => controller.abort()
    // `retries` asks again when a failed account is retried.
  }, [enabled, range, readyIds, retries])

  const retry = useCallback((accountId: string) => {
    setResults((prev) => {
      const next = { ...prev }
      delete next[accountId]
      return next
    })
    setRetries((prev) => ({ ...prev, [accountId]: (prev[accountId] ?? 0) + 1 }))
  }, [])

  const events = useMemo(() => {
    const merged: AccountEvent[] = []
    for (const account of accounts) {
      if (account.status !== 'ready') continue
      const result = results[account.accountId]
      // An older range's events stay until the new ones arrive, so paging doesn't flash empty.
      if (result === undefined) continue
      // Left out here rather than asked for by id, so showing a calendar again needs no new request.
      merged.push(...result.events.filter((event) => !hidden(event.accountId, event.calendarId)))
    }
    return merged.sort(compareEvents)
  }, [results, accounts, hidden])

  const failed = ready
    .filter((account) => results[account.accountId]?.failed === true)
    .map((account) => ({ accountId: account.accountId, address: account.address }))
  const loading = ready.length > 0 && ready.every((account) => results[account.accountId] === undefined)

  return { events, loading, failed, retry }
}
