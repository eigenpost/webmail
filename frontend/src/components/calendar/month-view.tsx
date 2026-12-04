/**
 * Six weeks of days, each with up to three events and "+N more", which, like the day's number,
 * opens that day in the week view. Days outside the month are muted.
 */
import { cn } from '@imapio/ui/lib/utils'
import { useCalendar } from '@/context/calendar-context'
import { useClock } from '@/hooks/use-clock'
import { useT } from '@/i18n'
import { eventStart, occurrenceKey, occursOn, sameDay, type AccountEvent } from '@/lib/calendar-dates'
import { formatDayNumber, formatFullDay, formatTime, formatWeekdayLong, formatWeekdayShort } from '@/lib/calendar-format'
import { DEFAULT_CALENDAR_COLOUR } from './colours'

const SHOWN = 3

export function MonthView({
  month,
  days,
  events,
  now,
  onOpenDay,
}: {
  month: Date
  /** 42 days, from the first week's start. */
  days: Date[]
  events: AccountEvent[]
  now: Date
  onOpenDay: (day: Date) => void
}) {
  const t = useT()
  const clock = useClock()
  const { calendarOf, openEditor } = useCalendar()
  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <div className="grid shrink-0 grid-cols-7 border-b">
        {days.slice(0, 7).map((day) => (
          <abbr
            key={day.getTime()}
            title={formatWeekdayLong(day)}
            className="py-2 text-center text-sm text-muted-foreground no-underline"
          >
            {formatWeekdayShort(day)}
          </abbr>
        ))}
      </div>
      <div className="grid min-h-0 flex-1 grid-cols-7 grid-rows-6">
        {days.map((day) => {
          const dayEvents = events.filter((event) => occursOn(event, day))
          const more = dayEvents.length - SHOWN
          const outside = day.getMonth() !== month.getMonth()
          const today = sameDay(day, now)
          return (
            <div key={day.getTime()} className="flex min-h-0 min-w-0 flex-col gap-0.5 overflow-hidden border-e border-b p-1 nth-[7n]:border-e-0">
              <button
                type="button"
                aria-label={formatFullDay(day)}
                aria-current={today ? 'date' : undefined}
                onClick={() => onOpenDay(day)}
                className={cn(
                  'flex size-7 shrink-0 items-center justify-center rounded-lg text-sm tabular-nums outline-none hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring',
                  outside && 'text-muted-foreground',
                  today && 'bg-primary text-primary-foreground hover:bg-primary/90',
                )}
              >
                {formatDayNumber(day)}
              </button>
              {dayEvents.slice(0, SHOWN).map((event) => {
                const colour = calendarOf(event.accountId, event.calendarId)?.color ?? DEFAULT_CALENDAR_COLOUR
                return (
                  <button
                    key={occurrenceKey(event)}
                    type="button"
                    onClick={() => openEditor({ kind: 'edit', event })}
                    className="flex min-w-0 items-center gap-1.5 rounded-md px-1 text-start text-xs outline-none hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring"
                  >
                    <span aria-hidden="true" className="size-1.5 shrink-0 rounded-full" style={{ backgroundColor: colour }} />
                    {!event.allDay && (
                      <span className="shrink-0 text-muted-foreground tabular-nums">{formatTime(eventStart(event), clock)}</span>
                    )}
                    <span dir="auto" className="min-w-0 truncate bidi-start">
                      {event.title || t('calendar.event.untitled')}
                    </span>
                  </button>
                )
              })}
              {more > 0 && (
                <button
                  type="button"
                  onClick={() => onOpenDay(day)}
                  className="self-start rounded-md px-1 text-xs text-muted-foreground outline-none hover:bg-muted hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring"
                >
                  {t('calendar.page.more', { count: more })}
                </button>
              )}
            </div>
          )
        })}
      </div>
    </div>
  )
}
