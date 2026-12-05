/**
 * The sheet's calendar: the small month, the chosen day's agenda below it (which scrolls while the
 * month stays), and the calendars at the foot. The phone's calendar page shows the same.
 */
import { useMemo, useState } from 'react'
import { useNavigate } from 'react-router'
import { Maximize2Icon } from 'lucide-react'
import { ToolbarIconButton } from '@/components/pane-toolbar'
import { useT } from '@/i18n'
import { withViewTransition } from '@imapio/ui/lib/view-transition'
import { useCalendar } from '@/context/calendar-context'
import { useCalendarEvents } from '@/hooks/use-calendar-events'
import { formatLocale } from '@imapio/i18n/format-date'
import { addDays, firstDayOfWeek, monthGrid, startOfDay, startOfMonth } from '@/lib/calendar-dates'
import { Agenda } from './agenda'
import { CalendarList } from './calendar-list'
import { MiniMonth } from './mini-month'
import { daysWithEvents, newEventTimes, useCreateReason, useMinute } from './calendar-hooks'

/** The calendar page the side panel expands to. */
export const CALENDAR_PATH = '/calendar'

export function CalendarPanel() {
  const t = useT()
  const navigate = useNavigate()
  const { openEditor } = useCalendar()
  const now = useMinute()
  const [selected, setSelected] = useState(() => startOfDay(new Date()))
  const [month, setMonth] = useState(() => startOfMonth(new Date()))
  const firstDay = firstDayOfWeek(formatLocale())
  const grid = monthGrid(month, firstDay)
  const from = grid[0]
  const to = addDays(grid[grid.length - 1], 1)
  // The range as a value, so a re-render with the same month asks nothing.
  const fromTime = from.getTime()
  const toTime = to.getTime()
  const range = useMemo(() => ({ from: new Date(fromTime), to: new Date(toTime) }), [fromTime, toTime])
  const data = useCalendarEvents(range.from, range.to)
  const eventDays = useMemo(() => daysWithEvents(data.events), [data.events])
  const createReason = useCreateReason()

  return (
    <div className="flex h-full min-h-0 flex-col gap-3 px-3 pt-3">
      <div className="shrink-0">
        <MiniMonth
          month={month}
          onMonthChange={setMonth}
          selected={selected}
          onSelect={setSelected}
          eventDays={eventDays}
          firstDay={firstDay}
          end={
            // The wrapper is where focus returns when Back shrinks the full calendar into the panel.
            <span data-full-calendar="" className="contents">
              <ToolbarIconButton
                label={t('calendar.sheet.expand')}
                onClick={() => withViewTransition(() => void navigate(CALENDAR_PATH), { waitFor: '[data-calendar-page]', focus: '[data-calendar-page]' })}
              >
                <Maximize2Icon />
              </ToolbarIconButton>
            </span>
          }
        />
      </div>
      <div className="-mx-3 min-h-0 flex-1 overflow-y-auto px-3">
        <Agenda
          day={selected}
          now={now}
          data={data}
          canCreate={createReason}
          onNew={() => openEditor({ kind: 'new', ...newEventTimes(selected, now), allDay: false })}
        />
      </div>
      <div className="-mx-3 max-h-[40%] shrink-0 overflow-y-auto border-t px-3 py-2">
        <CalendarList />
      </div>
    </div>
  )
}
