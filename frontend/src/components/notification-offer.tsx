/**
 * The mail screen's one line offering new-mail notifications, at the top of the list pane like
 * the auto-reply line. While they're off: "Get notified of new mail", Turn on asks the browser
 * and on yes turns them on for the person. While they're on but this browser was never asked
 * (they were turned on on another device): "Allow notifications here". "Not now" hides it on
 * this device for good; Settings keeps the full controls.
 */
import { useContext, useState } from 'react'
import { Button } from '@eigenpost/ui/components/button'
import { PreferencesContext } from '@/context/preferences-context'
import { usePreference } from '@/hooks/use-preference'
import { useT } from '@/i18n'
import {
  dismissOffer,
  offerDismissed,
  requestNotificationPermission,
  useNotificationPermission,
} from '@/lib/notification-permission'

export interface NotificationOfferProps {
  /** The line is gone, with the button that had focus: the caller moves focus on. */
  onDismissed: () => void
}

export function NotificationOffer({ onDismissed }: NotificationOfferProps) {
  const t = useT()
  const preferences = useContext(PreferencesContext)
  const enabled = usePreference('notifications')
  const permission = useNotificationPermission()
  const [dismissed, setDismissed] = useState(offerDismissed)
  const [asking, setAsking] = useState(false)

  // A browser that refused can only be changed in its own settings, which Settings points to.
  if (dismissed || permission === 'unsupported' || permission === 'denied') return null
  if (enabled && permission !== 'default') return null

  async function turnOn() {
    setAsking(true)
    const answer = await requestNotificationPermission()
    setAsking(false)
    if (answer === 'granted' && !enabled) preferences?.setPreference('notifications', true)
  }

  return (
    <div className="flex items-center justify-between gap-1 border-b px-3 py-2 text-xs text-muted-foreground pointer-coarse:py-0">
      <span className="min-w-0 flex-1 ps-1 wrap-break-word">
        {enabled ? t('shell.notificationOffer.allowHere') : t('shell.notificationOffer.offer')}
      </span>
      <Button
        type="button"
        variant="ghost"
        size="xs"
        disabled={asking}
        onClick={() => void turnOn()}
        className="shrink-0 bg-primary/10 text-brand-text hover:bg-primary/20 hover:text-brand-text dark:hover:bg-primary/20"
      >
        {enabled ? t('shell.notificationOffer.allow') : t('shell.notificationOffer.turnOn')}
      </Button>
      <Button
        type="button"
        variant="ghost"
        size="xs"
        onClick={() => {
          dismissOffer()
          setDismissed(true)
          onDismissed()
        }}
        className="shrink-0 text-muted-foreground hover:text-foreground"
      >
        {t('shell.notificationOffer.notNow')}
      </Button>
    </div>
  )
}
