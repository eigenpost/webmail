/**
 * `/calendar`: the calendar filling the mail area, beside the folder rail. Week or month (kept in
 * preferences), the small month and the calendars in a left column from 1280 px (behind a toggle
 * below that). Phones show the sheet's month and agenda. Back to mail returns to the last mail
 * address, and the sheet is as it was.
 */
import { useMemo, useState, type ReactNode } from 'react'
import { useNavigate } from 'react-router'
import { ArrowLeftIcon, CalendarDaysIcon, CalendarRangeIcon, ChevronLeftIcon, ChevronRightIcon, ListIcon, PlusIcon } from 'lucide-react'
import type { CalendarEventInput } from '@imapio/api/types'
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@imapio/ui/components/alert-dialog'
import { Button } from '@imapio/ui/components/button'
import { SidebarInset, SidebarProvider, SidebarTrigger } from '@imapio/ui/components/sidebar'
import { Unavailable } from '@imapio/ui/components/unavailable'
import { NoticeSlot } from '@imapio/ui/components/notice-host'
import { useNotify } from '@imapio/ui/lib/notify'
import { cn } from '@imapio/ui/lib/utils'
import { formatLocale } from '@imapio/i18n/format-date'
import { AppSidebar } from '@/components/app-sidebar'
import { ToolbarIconButton } from '@/components/pane-toolbar'
import { useCalendar } from '@/context/calendar-context'
import { usePreferences } from '@/context/preferences-context'
import { useCalendarEvents } from '@/hooks/use-calendar-events'
import { useFolders } from '@/hooks/use-folders'
import { RAIL_WIDTH } from '@/hooks/use-icon-rail'
import { useLayoutMode } from '@/hooks/use-layout-mode'
import { useSession } from '@/hooks/use-session'
import { useT } from '@/i18n'
import { ApiError, updateEvent } from '@/lib/api'
import {
  addDays,
  addMonths,
  firstDayOfWeek,
  monthGrid,
  startOfDay,
  startOfMonth,
  weekDays,
  type AccountEvent,
} from '@/lib/calendar-dates'
import { formatMonthTitle, formatWeekTitle } from '@/lib/calendar-format'
import { readLastMailUrl } from '@/lib/last-mail-url'
import { mailPath } from '@/lib/mail-route'
import { preferenceOf, type CalendarView } from '@/lib/preferences'
import { openNewComposeWindow } from '@/lib/read-window'
import { CalendarList } from './calendar-list'
import { CalendarPanel } from './calendar-panel'
import { daysWithEvents, useCreateReason, useMinute } from './calendar-hooks'
import { MiniMonth } from './mini-month'
import { MonthView } from './month-view'
import { Segmented } from './segmented'
import { WeekView } from './week-view'
import { withViewTransition } from '@imapio/ui/lib/view-transition'

export function CalendarPage({ accountId }: { accountId: string }) {
  return (
    // The folders fold to the rail: the calendar wants the width.
    <SidebarProvider defaultOpen={false} className={`h-app ${RAIL_WIDTH}`}>
      <CalendarSidebar accountId={accountId} />
      <SidebarInset className="min-w-0">
        <CalendarScreen />
        <NoticeSlot />
      </SidebarInset>
    </SidebarProvider>
  )
}

function CalendarSidebar({ accountId }: { accountId: string }) {
  const navigate = useNavigate()
  const { data: folders, loading, error } = useFolders(accountId)
  return (
    <AppSidebar
      folders={folders}
      foldersLoading={loading}
      foldersError={error}
      selectedFolder={null}
      folderHref={(folder) => mailPath(folder)}
      onSelectFolder={(folder) => void navigate(mailPath(folder))}
      // The mail's compose lives on the mail screen; from here it opens in a window of its own.
      onCompose={() => openNewComposeWindow(accountId, (path) => void navigate(path))}
    />
  )
}

/** The body of a change that moves an occurrence to `start`–`end`, all else kept. */
function movedInput(event: AccountEvent, start: Date, end: Date): CalendarEventInput & { etag: string } {
  return {
    calendarId: event.calendarId,
    title: event.title,
    start: start.toISOString(),
    end: end.toISOString(),
    allDay: false,
    timeZone: event.timeZone,
    location: event.location,
    notes: event.notes,
    reminderMinutes: event.reminderMinutes,
    repeat: event.repeat,
    attendees: event.attendees.map((attendee) => ({ address: attendee.address, name: attendee.name })),
    etag: event.etag,
  }
}

function CalendarScreen() {
  const t = useT()
  const navigate = useNavigate()
  const notify = useNotify()
  const { session } = useSession()
  const { preferences, setPreference } = usePreferences()
  const { openEditor, eventsChanged, unavailable } = useCalendar()
  const layoutMode = useLayoutMode()
  const phone = layoutMode === 'phone'
  const view = preferenceOf(preferences, 'calendarView')
  const now = useMinute()
  const [anchor, setAnchor] = useState(() => startOfDay(new Date()))
  const [miniMonth, setMiniMonth] = useState(() => startOfMonth(new Date()))
  const [listOpen, setListOpen] = useState(false)
  const [moving, setMoving] = useState<{ event: AccountEvent; start: Date; end: Date } | null>(null)
  const firstDay = firstDayOfWeek(formatLocale())
  const createReason = useCreateReason()

  const days = view === 'week' ? weekDays(anchor, firstDay) : monthGrid(anchor, firstDay)
  const fromTime = days[0].getTime()
  const toTime = addDays(days[days.length - 1], 1).getTime()
  const range = useMemo(() => ({ from: new Date(fromTime), to: new Date(toTime) }), [fromTime, toTime])
  const data = useCalendarEvents(range.from, range.to, !phone)
  const miniDays = monthGrid(miniMonth, firstDay)
  const miniFrom = miniDays[0].getTime()
  const miniTo = addDays(miniDays[41], 1).getTime()
  const miniRange = useMemo(() => ({ from: new Date(miniFrom), to: new Date(miniTo) }), [miniFrom, miniTo])
  const miniData = useCalendarEvents(miniRange.from, miniRange.to, !phone)
  const eventDays = useMemo(() => daysWithEvents(miniData.events), [miniData.events])

  const userId = session.status === 'authenticated' ? session.userId : null
  const backTo = (userId !== null ? readLastMailUrl(userId) : null) ?? '/'
  const title = view === 'week' ? formatWeekTitle(days[0], days[6]) : formatMonthTitle(anchor)
  const step = (direction: 1 | -1) =>
    setAnchor((prev) => (view === 'week' ? addDays(prev, 7 * direction) : addMonths(prev, direction)))
  const openDay = (day: Date) => {
    setAnchor(startOfDay(day))
    setPreference('calendarView', 'week')
  }
  const chooseDay = (day: Date) => {
    setAnchor(startOfDay(day))
  }

  async function move(event: AccountEvent, start: Date, end: Date, scope: 'this' | 'all') {
    try {
      await updateEvent(
        event.accountId,
        event.eventId,
        movedInput(event, start, end),
        scope === 'this' && event.occurrence !== null ? { scope: 'this', occurrence: event.occurrence } : { scope: 'all' },
      )
    } catch (err) {
      if (err instanceof ApiError && err.code === 'event_changed') {
        notify({ tone: 'warning', text: t('calendar.editor.changedElsewhere') })
      } else {
        notify({ tone: 'danger', text: err instanceof Error ? err.message : String(err) })
      }
    } finally {
      eventsChanged()
    }
  }

  const viewItems: { value: CalendarView; label: string; icon: ReactNode; unavailable?: string }[] = [
    { value: 'week', label: t('calendar.page.week'), icon: <CalendarRangeIcon />, unavailable: phone ? t('calendar.page.wider') : undefined },
    { value: 'month', label: t('calendar.page.month'), icon: <CalendarDaysIcon />, unavailable: phone ? t('calendar.page.wider') : undefined },
  ]

  return (
    // Shares the side panel's name, so opening it grows the panel into this page and Back shrinks it again.
    <div data-calendar-page="" tabIndex={-1} className="flex min-h-0 flex-1 flex-col outline-none" style={{ viewTransitionName: 'side-panel' }}>
      <div className="@container flex h-pane-bar shrink-0 items-center gap-1 border-b px-3">
        {phone && <SidebarTrigger aria-label={t('shell.mailbox.menu')} />}
        <ToolbarIconButton label={t('calendar.page.backToMail')} onClick={() => withViewTransition(() => void navigate(backTo), { waitFor: 'aside[style*="side-panel"]', focus: '[data-full-calendar] button' })}>
          <ArrowLeftIcon className="rtl:-scale-x-100" />
        </ToolbarIconButton>
        {!phone && (
          <>
            <Button type="button" variant="outline" size="sm" className="ms-1" onClick={() => setAnchor(startOfDay(new Date()))}>
              {t('calendar.today')}
            </Button>
            <ToolbarIconButton label={view === 'week' ? t('calendar.page.previousWeek') : t('calendar.month.previous')} onClick={() => step(-1)}>
              <ChevronLeftIcon className="rtl:-scale-x-100" />
            </ToolbarIconButton>
            <ToolbarIconButton label={view === 'week' ? t('calendar.page.nextWeek') : t('calendar.month.next')} onClick={() => step(1)}>
              <ChevronRightIcon className="rtl:-scale-x-100" />
            </ToolbarIconButton>
            <h1 aria-live="polite" className="min-w-0 flex-1 truncate ps-1 text-sm font-semibold">
              {title}
            </h1>
          </>
        )}
        {phone && <div className="flex-1" />}
        {!phone && (
          <Button
            type="button"
            variant="ghost"
            size="sm"
            aria-pressed={listOpen}
            onClick={() => setListOpen((open) => !open)}
            className="aria-pressed:bg-muted xl:hidden"
          >
            <ListIcon />
            {t('calendar.list.title')}
          </Button>
        )}
        <Segmented
          label={t('calendar.page.view')}
          value={view}
          onChange={(next) => setPreference('calendarView', next)}
          items={viewItems}
        />
        {!phone &&
          (createReason !== undefined ? (
            <Unavailable reason={createReason}>
              <Button type="button" size="sm" className="ms-1">
                <PlusIcon />
                {t('calendar.newEvent')}
              </Button>
            </Unavailable>
          ) : (
            <Button
              type="button"
              size="sm"
              className="ms-1"
              onClick={() => {
                const start = new Date(anchor.getFullYear(), anchor.getMonth(), anchor.getDate(), 9)
                openEditor({ kind: 'new', start, end: new Date(start.getTime() + 60 * 60_000), allDay: false })
              }}
            >
              <PlusIcon />
              {t('calendar.newEvent')}
            </Button>
          ))}
      </div>
      {phone ? (
        <div className="min-h-0 flex-1">
          {unavailable ? <p className="px-3 pt-3 text-sm text-muted-foreground">{t('calendar.sheet.unavailable')}</p> : <CalendarPanel />}
        </div>
      ) : unavailable ? (
        <p className="px-3 pt-3 text-sm text-muted-foreground">{t('calendar.sheet.unavailable')}</p>
      ) : (
        <div className="flex min-h-0 flex-1">
          <div className={cn('w-60 shrink-0 flex-col gap-4 overflow-y-auto border-e px-3 pt-3 pb-3 xl:flex', listOpen ? 'flex' : 'hidden')}>
            <MiniMonth
              month={miniMonth}
              onMonthChange={setMiniMonth}
              selected={anchor}
              onSelect={chooseDay}
              eventDays={eventDays}
              firstDay={firstDay}
            />
            <CalendarList defaultOpen />
          </div>
          <div className="flex min-h-0 min-w-0 flex-1 flex-col">
            {data.failed.map((failure) => (
              <p key={failure.accountId} className="flex flex-wrap items-center gap-x-2 border-b px-3 py-1.5 text-sm text-muted-foreground">
                <span>{t('calendar.agenda.unavailableFor', { address: failure.address })}</span>
                <Button type="button" variant="link" size="sm" className="h-auto p-0" onClick={() => data.retry(failure.accountId)}>
                  {t('calendar.agenda.tryAgain')}
                </Button>
              </p>
            ))}
            {view === 'week' ? (
              <WeekView
                days={days}
                events={data.events}
                now={now}
                onMove={(event, start, end) => {
                  if (event.occurrence !== null) setMoving({ event, start, end })
                  else void move(event, start, end, 'all')
                }}
                onCreate={(start, end) => {
                  if (createReason === undefined) openEditor({ kind: 'new', start, end, allDay: false })
                }}
              />
            ) : (
              <MonthView month={anchor} days={days} events={data.events} now={now} onOpenDay={openDay} />
            )}
          </div>
        </div>
      )}
      <AlertDialog open={moving !== null} onOpenChange={(open) => !open && setMoving(null)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t('calendar.scope.saveTitle')}</AlertDialogTitle>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t('common.cancel')}</AlertDialogCancel>
            <AlertDialogAction
              variant="outline"
              onClick={() => {
                if (moving !== null) void move(moving.event, moving.start, moving.end, 'this')
                setMoving(null)
              }}
            >
              {t('calendar.scope.thisEvent')}
            </AlertDialogAction>
            <AlertDialogAction
              onClick={() => {
                if (moving !== null) void move(moving.event, moving.start, moving.end, 'all')
                setMoving(null)
              }}
            >
              {t('calendar.scope.allEvents')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  )
}
