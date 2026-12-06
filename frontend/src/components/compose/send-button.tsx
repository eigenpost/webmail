/**
 * Compose's Send, split: the button sends now, and the chevron beside it offers Send and archive
 * for a reply or forward from a conversation, and a time to send later instead (Tomorrow
 * morning, Monday morning, or a date and time picked in a dialog).
 * Times are the browser's local ones in the person's clock; the server gets the instant.
 */
import { useId, useState, type SyntheticEvent } from 'react'
import { ArchiveIcon, CalendarClockIcon, CalendarDaysIcon, ChevronDownIcon, SendIcon, SunriseIcon } from 'lucide-react'
import { Button } from '@eigenpost/ui/components/button'
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@eigenpost/ui/components/dialog'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@eigenpost/ui/components/dropdown-menu'
import { Input } from '@eigenpost/ui/components/input'
import { Label } from '@eigenpost/ui/components/label'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@eigenpost/ui/components/select'
import { Tooltip, TooltipContent, TooltipTrigger } from '@eigenpost/ui/components/tooltip'
import { UnavailableMenuItem } from '@eigenpost/ui/components/unavailable'
import { useClock } from '@/hooks/use-clock'
import { useT } from '@/i18n'
import { formatLocale, formatSendTime, type Clock } from '@eigenpost/i18n/format-date'
import { isSchedulable, mondayMorning, tomorrowMorning } from '@/lib/schedule-times'

export interface SendButtonProps {
  /** The compose form Send submits. */
  formId: string
  /** What is in flight: the label says which. */
  busy: 'sending' | 'scheduling' | null
  disabled: boolean
  /** Why a later time can't be chosen now (offline, no outgoing server); Send itself still
   * reports its own failure. */
  scheduleUnavailable?: string
  onSchedule: (sendAt: Date) => void
  /** Send, then archive the conversation answered; absent outside a conversation. Unavailable
   * for the same reasons as a later time. */
  onSendAndArchive?: () => void
}

/** The menu and dialog are portalled out of compose's header, but React still bubbles their
 * events through it: a press there would start dragging the compose tile, and a right-click
 * would open the header's own menu. */
const keepInside = {
  onPointerDown: (event: SyntheticEvent) => event.stopPropagation(),
  onContextMenu: (event: SyntheticEvent) => event.stopPropagation(),
}

export function SendButton({ formId, busy, disabled, scheduleUnavailable, onSchedule, onSendAndArchive }: SendButtonProps) {
  const t = useT()
  const clock = useClock()
  // The quick times are worked out when the menu opens, not once per compose.
  const [now, setNow] = useState(() => new Date())
  const [picking, setPicking] = useState(false)

  // With Send and archive in it, the menu is more than a time to send.
  const menuLabel = onSendAndArchive ? t('compose.sendOptions') : t('compose.schedule.menu')
  const tomorrow = tomorrowMorning(now)
  const monday = mondayMorning(now)
  const quick = [
    { id: 'tomorrow', label: t('compose.schedule.tomorrow'), icon: <SunriseIcon />, at: tomorrow },
    // On a Sunday they are the same morning; Tomorrow says it.
    ...(monday.getTime() === tomorrow.getTime()
      ? []
      : [{ id: 'monday', label: t('compose.schedule.monday'), icon: <CalendarDaysIcon />, at: monday }]),
  ].filter((choice) => isSchedulable(choice.at, now))

  return (
    <div className="flex items-center">
      <Button
        type="submit"
        form={formId}
        size="sm"
        className="rounded-s-full rounded-e-none ps-4 pe-3 pointer-coarse:h-11"
        disabled={disabled}
      >
        <SendIcon className="rtl:-scale-x-100" />
        {busy === 'sending' ? t('compose.sending') : busy === 'scheduling' ? t('compose.schedule.scheduling') : t('compose.send')}
      </Button>
      <DropdownMenu
        onOpenChange={(open) => {
          if (open) setNow(new Date())
        }}
      >
        <Tooltip>
          <TooltipTrigger
            render={
              <DropdownMenuTrigger
                render={
                  <Button
                    type="button"
                    size="sm"
                    aria-label={menuLabel}
                    disabled={disabled}
                    // A hairline in the button's own colour keeps the two halves apart.
                    className="rounded-s-none rounded-e-full border-s-primary-foreground/25 px-2 pointer-coarse:h-11 pointer-coarse:min-w-11"
                  />
                }
              />
            }
          >
            <ChevronDownIcon />
          </TooltipTrigger>
          <TooltipContent>{menuLabel}</TooltipContent>
        </Tooltip>
        <DropdownMenuContent align="end" className="w-auto min-w-56" {...keepInside}>
          {onSendAndArchive && (
            <>
              {scheduleUnavailable !== undefined ? (
                <UnavailableMenuItem reason={scheduleUnavailable} icon={<ArchiveIcon />}>
                  {t('compose.sendAndArchive')}
                </UnavailableMenuItem>
              ) : (
                <DropdownMenuItem onClick={onSendAndArchive}>
                  <ArchiveIcon />
                  {t('compose.sendAndArchive')}
                </DropdownMenuItem>
              )}
              <DropdownMenuSeparator />
            </>
          )}
          {scheduleUnavailable !== undefined ? (
            <>
              {quick.map((choice) => (
                <UnavailableMenuItem key={choice.id} reason={scheduleUnavailable} icon={choice.icon}>
                  {choice.label}
                </UnavailableMenuItem>
              ))}
              <DropdownMenuSeparator />
              <UnavailableMenuItem reason={scheduleUnavailable} icon={<CalendarClockIcon />}>
                {t('compose.schedule.pick')}
              </UnavailableMenuItem>
            </>
          ) : (
            <>
              {quick.map((choice) => (
                <DropdownMenuItem key={choice.id} onClick={() => onSchedule(choice.at)}>
                  {choice.icon}
                  <span className="flex-1">{choice.label}</span>
                  <span className="ms-4 text-xs text-muted-foreground tabular-nums">
                    {formatSendTime(choice.at.toISOString(), now, undefined, clock)}
                  </span>
                </DropdownMenuItem>
              ))}
              <DropdownMenuSeparator />
              <DropdownMenuItem onClick={() => setPicking(true)}>
                <CalendarClockIcon />
                {t('compose.schedule.pick')}
              </DropdownMenuItem>
            </>
          )}
        </DropdownMenuContent>
      </DropdownMenu>
      <Dialog open={picking} onOpenChange={setPicking}>
        <DialogContent className="sm:max-w-sm" {...keepInside}>
          {picking && (
            <PickForm
              clock={clock}
              onPick={(sendAt) => {
                setPicking(false)
                onSchedule(sendAt)
              }}
            />
          )}
        </DialogContent>
      </Dialog>
    </div>
  )
}

/** `date` as an `<input type="date">` value, in local time. */
function dayValue(date: Date): string {
  const pad = (value: number) => String(value).padStart(2, '0')
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}`
}

/** Whether the clock shows 12 hours: the person's choice, else the locale's own. */
function twelveHour(clock: Clock | undefined): boolean {
  if (clock !== undefined) return clock === '12h'
  const cycle = new Intl.DateTimeFormat(formatLocale(), { hour: 'numeric' }).resolvedOptions().hourCycle
  return cycle === 'h11' || cycle === 'h12'
}

/** The locale's names for before and after noon ("AM", "PM"). */
function dayPeriods(): { am: string; pm: string } {
  const format = new Intl.DateTimeFormat(formatLocale(), { hour: 'numeric', hourCycle: 'h12' })
  const period = (hour: number) =>
    format.formatToParts(new Date(2000, 0, 1, hour)).find((part) => part.type === 'dayPeriod')?.value ?? ''
  return { am: period(9) || 'AM', pm: period(21) || 'PM' }
}

/** A whole number from `text` within [min, max], else `null`. */
function wholeIn(text: string, min: number, max: number): number | null {
  if (!/^\d{1,2}$/.test(text.trim())) return null
  const value = Number(text)
  return value >= min && value <= max ? value : null
}

/** The picker's date and time fields. Starts on the next whole hour. */
function PickForm({ clock, onPick }: { clock: Clock | undefined; onPick: (sendAt: Date) => void }) {
  const t = useT()
  const id = useId()
  const [twelve] = useState(() => twelveHour(clock))
  const [periods] = useState(dayPeriods)
  const [opened, setOpened] = useState(() => new Date())
  const [initial] = useState(() => {
    const next = new Date(opened)
    next.setHours(next.getHours() + 1, 0, 0, 0)
    return next
  })
  const [day, setDay] = useState(() => dayValue(initial))
  const [hour, setHour] = useState(() => {
    const value = initial.getHours()
    return String(twelve ? value % 12 || 12 : value).padStart(twelve ? 1 : 2, '0')
  })
  const [minute, setMinute] = useState('00')
  const [period, setPeriod] = useState<'am' | 'pm'>(() => (initial.getHours() < 12 ? 'am' : 'pm'))

  const latest = new Date(opened)
  latest.setFullYear(latest.getFullYear() + 1)

  /** The chosen moment in local time, or `null` while a field doesn't make one. */
  function chosen(): Date | null {
    const match = /^(\d{4})-(\d{2})-(\d{2})$/.exec(day)
    const h = twelve ? wholeIn(hour, 1, 12) : wholeIn(hour, 0, 23)
    const m = wholeIn(minute, 0, 59)
    if (match === null || h === null || m === null) return null
    const hours = twelve ? (h % 12) + (period === 'pm' ? 12 : 0) : h
    return new Date(Number(match[1]), Number(match[2]) - 1, Number(match[3]), hours, m, 0, 0)
  }
  const sendAt = chosen()
  const valid = sendAt !== null && isSchedulable(sendAt, opened)

  function handleSubmit(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault()
    event.stopPropagation()
    const current = new Date()
    if (sendAt === null || !isSchedulable(sendAt, current)) {
      // The dialog stood open past the time: Schedule turns off rather than send a refused time.
      setOpened(current)
      return
    }
    onPick(sendAt)
  }

  return (
    <form onSubmit={handleSubmit} className="flex flex-col gap-4">
      <DialogHeader>
        <DialogTitle>{t('compose.schedule.title')}</DialogTitle>
      </DialogHeader>
      <div className="flex flex-col gap-2">
        <Label htmlFor={`${id}-day`}>{t('compose.schedule.date')}</Label>
        <Input
          id={`${id}-day`}
          type="date"
          required
          value={day}
          min={dayValue(opened)}
          max={dayValue(latest)}
          onChange={(event) => setDay(event.target.value)}
        />
      </div>
      <fieldset className="flex flex-col gap-2">
        <legend className="mb-2 text-sm leading-none font-medium">{t('compose.schedule.time')}</legend>
        <div className="flex items-center gap-2">
          {/* Hours before minutes in every script. */}
          <div dir="ltr" className="flex items-center gap-1">
            <Input
              aria-label={t('compose.schedule.hour')}
              inputMode="numeric"
              autoComplete="off"
              maxLength={2}
              value={hour}
              onChange={(event) => setHour(event.target.value)}
              className="w-14 text-center tabular-nums"
            />
            <span aria-hidden className="text-muted-foreground">:</span>
            <Input
              aria-label={t('compose.schedule.minute')}
              inputMode="numeric"
              autoComplete="off"
              maxLength={2}
              value={minute}
              onChange={(event) => setMinute(event.target.value)}
              onBlur={() => {
                const value = wholeIn(minute, 0, 59)
                if (value !== null) setMinute(String(value).padStart(2, '0'))
              }}
              className="w-14 text-center tabular-nums"
            />
          </div>
          {twelve && (
            <Select
              value={period}
              onValueChange={(next) => {
                if (next === 'am' || next === 'pm') setPeriod(next)
              }}
            >
              <SelectTrigger aria-label={t('compose.schedule.period')} className="w-20">
                <SelectValue>{() => periods[period]}</SelectValue>
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="am">{periods.am}</SelectItem>
                <SelectItem value="pm">{periods.pm}</SelectItem>
              </SelectContent>
            </Select>
          )}
        </div>
      </fieldset>
      <DialogFooter>
        <Button type="submit" disabled={!valid}>
          {t('compose.schedule.confirm')}
        </Button>
      </DialogFooter>
    </form>
  )
}
