/**
 * The side panel's toggle, at the far end of the bar nearest the window's edge. It names the panel,
 * not one of its tabs, since the panel holds more than the calendar. While the panel is open its own
 * bar has Close in this corner, so the toggle steps aside. Phones reach the panel from the account
 * menu instead.
 */
import { PanelRightIcon } from 'lucide-react'
import { Button } from '@eigenpost/ui/components/button'
import { Tooltip, TooltipContent, TooltipTrigger } from '@eigenpost/ui/components/tooltip'
import { Unavailable } from '@eigenpost/ui/components/unavailable'
import { useContext } from 'react'
import { CalendarContext, useSheet } from '@/context/calendar-context'
import { useLayoutMode } from '@/hooks/use-layout-mode'
import { useT } from '@/i18n'

export function SheetButton() {
  const t = useT()
  const sheet = useSheet()
  const calendar = useContext(CalendarContext)
  const phone = useLayoutMode() === 'phone'
  if (sheet === null || calendar === null || phone || sheet.open) return null
  const label = t('calendar.sheet.toggle')
  if (calendar.unavailable) {
    return (
      <Unavailable reason={t('calendar.sheet.unavailable')}>
        <Button type="button" variant="ghost" size="icon-sm" aria-label={label} className="shrink-0">
          <PanelRightIcon className="rtl:-scale-x-100" />
        </Button>
      </Unavailable>
    )
  }
  return (
    <Tooltip>
      <TooltipTrigger
        render={
          <Button
            type="button"
            variant="ghost"
            size="icon-sm"
            aria-label={label}
            onClick={sheet.toggle}
            className="shrink-0"
          />
        }
      >
        <PanelRightIcon className="rtl:-scale-x-100" />
      </TooltipTrigger>
      <TooltipContent>{label}</TooltipContent>
    </Tooltip>
  )
}
