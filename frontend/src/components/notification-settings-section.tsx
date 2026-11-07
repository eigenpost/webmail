/**
 * The new-mail notification setting (spec 014 FR-008): off by default, per browser.
 * The browser is asked for permission only when the person turns it on; a refusal
 * leaves it off and shows the browser's answer for a moment. Shown as an On · Off
 * `ChoiceGroup` like every other option (spec 020 R14), though it lives in this browser,
 * not in the preferences.
 */
import { useEffect, useState } from 'react'
import { ChoiceGroup } from '@/components/preference-choice-group'
import { ON_OFF } from '@/lib/preference-choices'
import {
  notificationsActive,
  notificationsSupported,
  storeNotificationsSetting,
} from '@/lib/notification-setting'

export const NOTIFICATION_REASON_MS = 5000

export function NotificationSettingsSection() {
  const supported = notificationsSupported()
  const [on, setOn] = useState(notificationsActive)
  const [busy, setBusy] = useState(false)
  const [reason, setReason] = useState<string | null>(null)

  useEffect(() => {
    if (reason === null) return
    const timer = setTimeout(() => setReason(null), NOTIFICATION_REASON_MS)
    return () => clearTimeout(timer)
  }, [reason])

  async function handleChange(checked: boolean) {
    setReason(null)
    if (!checked) {
      if (!storeNotificationsSetting(false)) {
        setReason("Couldn't save setting")
        return
      }
      setOn(false)
      return
    }
    setBusy(true)
    let permission: NotificationPermission
    try {
      permission = await Notification.requestPermission()
    } catch (err) {
      console.warn('Notification permission request failed', err)
      setReason('Permission request failed')
      return
    } finally {
      setBusy(false)
    }
    if (permission !== 'granted') {
      setReason(permission === 'denied' ? 'Blocked by the browser' : 'Permission not given')
      return
    }
    if (!storeNotificationsSetting(true)) {
      setReason("Couldn't save setting")
      return
    }
    setOn(true)
  }

  return (
    <div className="flex max-w-xl flex-col gap-6">
      <h2 className="text-lg font-semibold">Notifications</h2>
      <ChoiceGroup
        label="New mail notifications"
        description="Show a notification when new mail arrives."
        choices={ON_OFF}
        value={on}
        disabled={!supported || busy}
        onChange={(checked) => {
          if (checked !== on) void handleChange(checked)
        }}
      />
      {!supported && <p className="text-sm text-muted-foreground">Not supported by this browser</p>}
      {reason && (
        <p role="status" className="text-sm text-muted-foreground">
          {reason}
        </p>
      )}
    </div>
  )
}
