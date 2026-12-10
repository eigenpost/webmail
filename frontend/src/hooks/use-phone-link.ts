import { useCallback, useState } from 'react'
import { useNotify } from '@eigenpost/ui/lib/notify'
import { calendarErrorMessage } from '@/lib/calendar-errors'
import { requestPhoneLink } from '@/lib/api'

/**
 * Opens the calendar's phone setup link on the device the page is on: a fresh link each time, so one
 * that lapsed while the page stood open never fails. The server answers each device with what it
 * installs (the Apple profile, or the DAVx5 link on Android), so the browser just goes there.
 */
export function useOpenPhoneLink(accountId: string): { open: () => Promise<void>; opening: boolean } {
  const notify = useNotify()
  const [opening, setOpening] = useState(false)
  const open = useCallback(async () => {
    setOpening(true)
    try {
      const fresh = await requestPhoneLink(accountId)
      window.location.assign(fresh.url)
    } catch (err) {
      notify({ tone: 'danger', text: calendarErrorMessage(err) })
    } finally {
      setOpening(false)
    }
  }, [accountId, notify])
  return { open, opening }
}
