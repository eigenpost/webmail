/**
 * The right sheet. From 1024 px a column after the reading area, outside the tiles, with its own
 * width; when the mail can't spare that width it lies over the reading area instead of squeezing the
 * message. Below 1024 px a sheet from the inline end that Back and Escape close. Its one tab is
 * Calendar; the tab strip has room for more.
 */
import { useEffect, useRef } from 'react'
import { useLocation, useNavigate } from 'react-router'
import { CalendarIcon, Maximize2Icon, XIcon } from 'lucide-react'
import { ResizeHandle } from '@imapio/ui/components/resize-handle'
import { Sheet, SheetContent, SheetTitle } from '@imapio/ui/components/sheet'
import { cn } from '@imapio/ui/lib/utils'
import { ToolbarIconButton } from '@/components/pane-toolbar'
import { useCalendar, useSheet } from '@/context/calendar-context'
import { useT } from '@/i18n'
import { CalendarPanel } from './calendar-panel'
import { Segmented } from './segmented'

export const CALENDAR_PATH = '/calendar'

interface Width {
  value: number
  min: number
  max: number
  defaultValue: number
  onChange: (px: number) => void
  onCommit: (px: number) => void
}

/** Whether a history entry is the one the narrow sheet pushed, so Back closes it. */
function sheetEntry(state: unknown): boolean {
  return typeof state === 'object' && state !== null && 'sheet' in state && state.sheet === true
}

export function RightSheet({ narrow, overlay, width }: { narrow: boolean; overlay: boolean; width: Width }) {
  const t = useT()
  const sheet = useSheet()
  const location = useLocation()
  const navigate = useNavigate()
  const open = sheet?.open ?? false
  const marked = sheetEntry(location.state)
  const wasMarked = useRef(marked)

  // Below 1024 px the open sheet has a history entry of its own: Back pops it and closes the sheet.
  useEffect(() => {
    const popped = wasMarked.current && !marked
    wasMarked.current = marked
    if (!narrow || !open) return
    if (popped) {
      sheet?.setOpen(false)
      return
    }
    if (!marked) {
      const state: unknown = location.state
      const base = typeof state === 'object' && state !== null ? state : {}
      void navigate(location.pathname + location.search, { state: { ...base, sheet: true } })
    }
  }, [narrow, open, marked, sheet, navigate, location.pathname, location.search, location.state])

  function close() {
    sheet?.setOpen(false)
    if (narrow && marked) void navigate(-1)
  }

  if (sheet === null) return null

  const body = <SheetBody onClose={close} />

  if (narrow) {
    return (
      <Sheet
        open={open}
        onOpenChange={(next) => {
          if (!next) close()
        }}
      >
        <SheetContent side="end" showCloseButton={false} className="w-full gap-0 p-0 sm:w-[400px] sm:max-w-none">
          <SheetTitle className="sr-only">{t('calendar.sheet.calendar')}</SheetTitle>
          {body}
        </SheetContent>
      </Sheet>
    )
  }

  if (!open) return null
  return (
    <aside
      aria-label={t('calendar.sheet.calendar')}
      style={{ width: width.value, viewTransitionName: 'side-panel' }}
      className={cn(
        'flex min-h-0 shrink-0 flex-col border-s bg-background',
        overlay ? 'absolute inset-y-0 end-0 z-30 shadow-lg' : 'relative',
      )}
    >
      <ResizeHandle
        aria-label={t('calendar.sheet.resize')}
        side="start"
        {...width}
        className="absolute inset-y-0 start-0 mx-0 -translate-x-1/2 rtl:translate-x-1/2"
      />
      {body}
    </aside>
  )
}

function SheetBody({ onClose }: { onClose: () => void }) {
  const t = useT()
  const navigate = useNavigate()
  const { unavailable } = useCalendar()
  const reason = unavailable ? t('calendar.sheet.unavailable') : undefined
  return (
    <div className="flex h-full min-h-0 flex-col">
      <div className="flex h-pane-bar shrink-0 items-center gap-1 border-b px-3">
        <div className="min-w-0 flex-1">
          <Segmented
            label={t('calendar.sheet.tabs')}
            value="calendar"
            onChange={() => {}}
            items={[{ value: 'calendar', label: t('calendar.sheet.calendar'), icon: <CalendarIcon />, unavailable: reason }]}
          />
        </div>
        <ToolbarIconButton label={t('calendar.sheet.expand')} unavailableReason={reason} onClick={() => void navigate(CALENDAR_PATH)}>
          <Maximize2Icon />
        </ToolbarIconButton>
        <ToolbarIconButton label={t('common.close')} onClick={onClose}>
          <XIcon />
        </ToolbarIconButton>
      </div>
      <div className="min-h-0 flex-1">
        {unavailable ? (
          <p className="px-3 pt-3 text-sm text-muted-foreground">{t('calendar.sheet.unavailable')}</p>
        ) : (
          <CalendarPanel />
        )}
      </div>
    </div>
  )
}
