/**
 * Reminders while Eigenpost is open. The next 24 hours of events load at start, when the tab comes
 * back into view and after each change; one timer waits for the next reminder. Each occurrence
 * reminds once per tab session, and never for an event that had already started when it loaded.
 * With Eigenpost closed nothing reminds: the phone's own calendar does that. Hidden calendars and
 * subscriptions don't remind; with reminders turned off this isn't mounted at all.
 */
import { useEffect, useEffectEvent, useRef, useState } from 'react'
import { ownerOf, useCalendar } from '@/context/calendar-context'
import { useClock } from '@/hooks/use-clock'
import { t } from '@/i18n'
import { listEvents } from '@/lib/api'
import { eventStart, occurrenceKey, type SourceEvent } from '@/lib/calendar-dates'
import { formatTime } from '@/lib/calendar-format'
import { notificationPermission } from '@/lib/notification-permission'
import { useNotify } from '@eigenpost/ui/lib/notify'
import { useHiddenCalendar } from './calendar-hooks'

const WINDOW_MS = 24 * 60 * 60 * 1000
export const SHOWN_KEY = 'imapio-reminded' // Stored name, kept from before the rename.
// setTimeout fires at once past about 24.8 days; nothing here waits that long, but a clock can jump.
const LONGEST_WAIT_MS = 2 ** 31 - 1

function readShown(): Set<string> {
  try {
    const raw = window.sessionStorage.getItem(SHOWN_KEY)
    const parsed: unknown = raw === null ? [] : JSON.parse(raw)
    return new Set(Array.isArray(parsed) ? parsed.filter((entry): entry is string => typeof entry === 'string') : [])
  } catch (err) {
    console.warn('Reading the reminders shown failed', err)
    return new Set()
  }
}

function storeShown(shown: Set<string>) {
  try {
    // Only the newest matter: older occurrences are long past.
    window.sessionStorage.setItem(SHOWN_KEY, JSON.stringify([...shown].slice(-200)))
  } catch (err) {
    // A reload in this tab may remind once more; nothing else is lost.
    console.warn('Saving the reminders shown failed', err)
  }
}

/** When `event` reminds, or `null` without a reminder. */
function remindAt(event: SourceEvent): number | null {
  if (event.reminderMinutes === null) return null
  return eventStart(event).getTime() - event.reminderMinutes * 60_000
}

async function showDesktop(text: string, tag: string, onClick: () => void) {
  if (notificationPermission() !== 'granted') return
  // Through the worker when there is one: some browsers (Chrome on Android) show nothing else.
  const registration =
    'serviceWorker' in navigator
      ? await navigator.serviceWorker.getRegistration().catch((err: unknown) => {
          console.warn('Finding the service worker failed', err)
          return undefined
        })
      : undefined
  if (registration) {
    try {
      await registration.showNotification(text, { tag, data: { open: null } })
    } catch (err) {
      console.warn('Showing a reminder notification failed', err)
    }
    return
  }
  try {
    const notification = new Notification(text, { tag })
    notification.onclick = () => {
      window.focus()
      notification.close()
      onClick()
    }
  } catch (err) {
    console.warn('Showing a reminder notification failed', err)
  }
}

export function Reminders() {
  const { sources, version, openEditor } = useCalendar()
  const notify = useNotify()
  const clock = useClock()
  const hidden = useHiddenCalendar()
  const [upcoming, setUpcoming] = useState<SourceEvent[]>([])
  const [visible, setVisible] = useState(0)
  const shown = useRef<Set<string> | null>(null)
  // Reminder notices stay until dismissed; signing out takes them away with the person's calendar.
  const dismissals = useRef<(() => void)[]>([])
  useEffect(() => {
    const list = dismissals.current
    return () => {
      for (const dismiss of list) dismiss()
    }
  }, [])
  // Accounts and links; a subscription is someone else's list and never reminds.
  const readyKeys = sources
    .filter((source) => source.status === 'ready' && source.kind !== 'subscription')
    .map((source) => `${source.kind === 'link' ? 'link' : 'account'}:${source.id}`)
    .join(',')

  // Coming back to the tab loads again: the phone may have changed the calendar meanwhile.
  useEffect(() => {
    const onVisible = () => {
      if (document.visibilityState === 'visible') setVisible((n) => n + 1)
    }
    document.addEventListener('visibilitychange', onVisible)
    return () => document.removeEventListener('visibilitychange', onVisible)
  }, [])

  useEffect(() => {
    if (readyKeys === '') return
    const controller = new AbortController()
    const now = Date.now()
    const from = new Date(now).toISOString()
    const to = new Date(now + WINDOW_MS).toISOString()
    const load = async () => {
      const lists = await Promise.all(
        readyKeys.split(',').map(async (key) => {
          const source = { kind: key.startsWith('link:') ? ('link' as const) : ('account' as const), id: key.slice(key.indexOf(':') + 1) }
          try {
            const events = await listEvents(ownerOf(source), { from, to }, { signal: controller.signal })
            return events.map((event): SourceEvent => ({ ...event, sourceId: source.id, sourceKind: source.kind }))
          } catch (err) {
            // The sheet shows the account's failure; reminders try again on the next load.
            if (!controller.signal.aborted) console.warn('Loading upcoming reminders failed', err)
            return []
          }
        }),
      )
      if (controller.signal.aborted) return
      setUpcoming(lists.flat().filter((event) => !event.allDay && eventStart(event).getTime() > now))
    }
    void load()
    return () => controller.abort()
  }, [readyKeys, version, visible])

  const remind = useEffectEvent((event: SourceEvent) => {
    const text = t('calendar.reminder.text', {
      title: event.title || t('calendar.event.untitled'),
      time: formatTime(eventStart(event), clock),
    })
    const open = () => openEditor({ kind: 'edit', event })
    dismissals.current.push(
      notify({ tone: 'neutral', text, persistent: true, action: { label: t('calendar.reminder.open'), onAction: open } }),
    )
    void showDesktop(text, `eigenpost-reminder-${occurrenceKey(event)}`, open)
  })

  // One timer, to the next reminder due.
  useEffect(() => {
    shown.current ??= readShown()
    const done = shown.current
    const due = upcoming
      .filter((event) => !done.has(occurrenceKey(event)) && !hidden(event.sourceId, event.calendarId))
      .map((event) => ({ event, at: remindAt(event) }))
      .filter((entry): entry is { event: SourceEvent; at: number } => entry.at !== null)
      .sort((a, b) => a.at - b.at)
    const next = due[0]
    if (next === undefined) return
    let timer = 0
    const fire = () => {
      const now = Date.now()
      if (next.at > now) {
        timer = window.setTimeout(fire, Math.min(next.at - now, LONGEST_WAIT_MS))
        return
      }
      // Every reminder due by now, together: a laptop waking from sleep owes several.
      for (const entry of due) {
        if (entry.at > now) break
        if (eventStart(entry.event).getTime() <= now) {
          done.add(occurrenceKey(entry.event))
          continue
        }
        done.add(occurrenceKey(entry.event))
        remind(entry.event)
      }
      storeShown(done)
      // The next one waits for its own timer.
      setUpcoming((prev) => [...prev])
    }
    fire()
    return () => window.clearTimeout(timer)
  }, [upcoming, hidden])

  return null
}
