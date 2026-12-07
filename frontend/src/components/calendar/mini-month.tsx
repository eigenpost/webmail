/**
 * The small month: six weeks of days, today ringed, the chosen day filled, a dot under each day with
 * events. One day takes the tab stop; arrow keys move the choice, Page Up and Page Down a month.
 */
import { useRef, type KeyboardEvent, type ReactNode } from 'react'
import { ChevronLeftIcon, ChevronRightIcon } from 'lucide-react'
import { Button } from '@eigenpost/ui/components/button'
import { cn } from '@eigenpost/ui/lib/utils'
import { useT } from '@/i18n'
import { addDays, addMonths, dayKey, monthGrid, sameDay, startOfMonth, type DayKey } from '@/lib/calendar-dates'
import { formatDayNumber, formatFullDay, formatMonthTitle, formatWeekdayLong, formatWeekdayNarrow } from '@/lib/calendar-format'

export function MiniMonth({
  month,
  onMonthChange,
  selected,
  onSelect,
  eventDays,
  firstDay,
  end,
}: {
  /** Any day in the month shown. */
  month: Date
  onMonthChange: (month: Date) => void
  selected: Date
  onSelect: (day: Date) => void
  /** Days carrying a dot. */
  /** Each day with events, and its dots' shades. */
  eventDays: ReadonlyMap<DayKey, readonly string[]>
  firstDay: number
  /** After the month's arrows: the side panel puts its way to the full calendar here. */
  end?: ReactNode
}) {
  const t = useT()
  const gridRef = useRef<HTMLDivElement>(null)
  const today = new Date()
  const days = monthGrid(month, firstDay)
  const shownMonth = month.getMonth()
  const offToday = !sameDay(selected, today) || startOfMonth(month).getTime() !== startOfMonth(today).getTime()

  function choose(day: Date, focus: boolean) {
    onSelect(day)
    if (day.getMonth() !== shownMonth || day.getFullYear() !== month.getFullYear()) onMonthChange(startOfMonth(day))
    if (focus) {
      // After the month has redrawn around it.
      requestAnimationFrame(() => {
        gridRef.current?.querySelector<HTMLButtonElement>(`[data-day="${dayKey(day)}"]`)?.focus()
      })
    }
  }

  function onKeyDown(event: KeyboardEvent<HTMLDivElement>) {
    const rtl = getComputedStyle(event.currentTarget).direction === 'rtl'
    const step: Record<string, number> = {
      ArrowLeft: rtl ? 1 : -1,
      ArrowRight: rtl ? -1 : 1,
      ArrowUp: -7,
      ArrowDown: 7,
    }
    let next: Date | null = null
    if (event.key in step) next = addDays(selected, step[event.key])
    else if (event.key === 'PageUp' || event.key === 'PageDown') {
      const target = addMonths(selected, event.key === 'PageUp' ? -1 : 1)
      const last = new Date(target.getFullYear(), target.getMonth() + 1, 0).getDate()
      next = new Date(target.getFullYear(), target.getMonth(), Math.min(selected.getDate(), last))
    } else if (event.key === 'Home') next = addDays(selected, -((selected.getDay() - firstDay + 7) % 7))
    else if (event.key === 'End') next = addDays(selected, 6 - ((selected.getDay() - firstDay + 7) % 7))
    if (next === null) return
    event.preventDefault()
    choose(next, true)
  }

  return (
    <div className="flex flex-col gap-2">
      <div className="flex items-center gap-1">
        <h3 className="min-w-0 flex-1 truncate ps-1 text-sm font-medium" aria-live="polite">
          {formatMonthTitle(month)}
        </h3>
        {offToday && (
          <Button type="button" variant="ghost" size="xs" onClick={() => choose(today, false)}>
            {t('calendar.today')}
          </Button>
        )}
        <Button
          type="button"
          variant="ghost"
          size="icon-sm"
          aria-label={t('calendar.month.previous')}
          onClick={() => onMonthChange(addMonths(month, -1))}
        >
          <ChevronLeftIcon className="rtl:-scale-x-100" />
        </Button>
        <Button
          type="button"
          variant="ghost"
          size="icon-sm"
          aria-label={t('calendar.month.next')}
          onClick={() => onMonthChange(addMonths(month, 1))}
        >
          <ChevronRightIcon className="rtl:-scale-x-100" />
        </Button>
        {end}
      </div>
      <div ref={gridRef} role="group" aria-label={formatMonthTitle(month)} onKeyDown={onKeyDown} className="grid grid-cols-7 gap-y-0.5">
        {days.slice(0, 7).map((day) => (
          <abbr
            key={`head-${dayKey(day)}`}
            title={formatWeekdayLong(day)}
            className="flex h-6 items-center justify-center text-xs text-muted-foreground no-underline"
          >
            {formatWeekdayNarrow(day)}
          </abbr>
        ))}
        {days.map((day) => {
          const key = dayKey(day)
          const isSelected = sameDay(day, selected)
          const isToday = sameDay(day, today)
          const outside = day.getMonth() !== shownMonth
          const shades = eventDays.get(key) ?? []
          const hasEvents = shades.length > 0
          return (
            <button
              key={key}
              type="button"
              data-day={key}
              tabIndex={isSelected ? 0 : -1}
              aria-pressed={isSelected}
              aria-current={isToday ? 'date' : undefined}
              aria-label={hasEvents ? t('calendar.month.dayWithEvents', { day: formatFullDay(day) }) : formatFullDay(day)}
              onClick={() => choose(day, false)}
              className={cn(
                'relative mx-auto flex size-8 flex-col items-center justify-center rounded-lg text-sm tabular-nums outline-none transition-colors pointer-coarse:size-10',
                'hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring',
                outside && 'text-muted-foreground',
                isToday && !isSelected && 'ring-1 ring-ring ring-inset',
                isSelected && 'bg-primary text-primary-foreground hover:bg-primary/90',
              )}
            >
              <span>{formatDayNumber(day)}</span>
              {hasEvents && (
                <span aria-hidden="true" className="absolute bottom-1 flex gap-0.5">
                  {shades.map((shade) => (
                    <span
                      key={shade}
                      className={cn('size-1 rounded-full', isSelected && 'bg-primary-foreground')}
                      // On the chosen day the dots take its text colour: a hue wouldn't show on the fill.
                      style={isSelected ? undefined : { backgroundColor: shade }}
                    />
                  ))}
                </span>
              )}
            </button>
          )
        })}
      </div>
    </div>
  )
}
