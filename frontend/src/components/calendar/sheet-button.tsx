/**
 * The header's Calendar button: opens or closes the right sheet, pressed while it is open. Without
 * any calendar server it stays, disabled with the reason. Phones reach the sheet from the account
 * menu instead.
 */
import { CalendarIcon } from 'lucide-react'
import { Button } from '@imapio/ui/components/button'
import { Tooltip, TooltipContent, TooltipTrigger } from '@imapio/ui/components/tooltip'
import { Unavailable } from '@imapio/ui/components/unavailable'
import { useContext } from 'react'
import { CalendarContext, useSheet } from '@/context/calendar-context'
import { useLayoutMode } from '@/hooks/use-layout-mode'
import { useT } from '@/i18n'

export function SheetButton() {
  const t = useT()
  const sheet = useSheet()
  const calendar = useContext(CalendarContext)
  const phone = useLayoutMode() === 'phone'
  if (sheet === null || calendar === null || phone) return null
  const label = t('calendar.sheet.calendar')
  if (calendar.unavailable) {
    return (
      <Unavailable reason={t('calendar.sheet.unavailable')}>
        <Button type="button" variant="ghost" size="icon-sm" aria-label={label} className="shrink-0">
          <CalendarIcon />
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
            aria-pressed={sheet.open}
            onClick={sheet.toggle}
            className="shrink-0 aria-pressed:bg-muted aria-pressed:text-foreground"
          />
        }
      >
        <CalendarIcon />
      </TooltipTrigger>
      <TooltipContent>{label}</TooltipContent>
    </Tooltip>
  )
}
