/**
 * The signed-in app's side of push on this device: it sends the browser's subscription again on start,
 * and opens the message a tapped notification points at. The worker keeps that message in IndexedDB
 * and, when a window is already open, also tells it; a window it opened itself reads it on start.
 */
import { useEffect, useRef } from 'react'
import { useNavigate } from 'react-router'
import { useSession } from '@/hooks/use-session'
import { currentMailOpener } from '@/lib/mail-opener'
import { mailPath } from '@/lib/mail-route'
import { syncPushDevice } from '@/lib/push'
import { isPushTarget, takePushTarget, type PushTarget } from '@/lib/push-target'

function workerMessages(): boolean {
  return typeof navigator !== 'undefined' && 'serviceWorker' in navigator && typeof indexedDB !== 'undefined'
}

export function usePushOpen(userId: string): void {
  const navigate = useNavigate()
  const { activeAccountId, setActiveAccountId } = useSession()
  // The tab's account is set once the account list is known; a target is opened only after that,
  // so the switch below isn't overwritten by the tab's saved account.
  const accountsKnown = activeAccountId !== null

  const latest = useRef({ navigate, setActiveAccountId })
  useEffect(() => {
    latest.current = { navigate, setActiveAccountId }
  })

  useEffect(() => {
    void syncPushDevice()
  }, [userId])

  useEffect(() => {
    if (!accountsKnown || !workerMessages()) return
    let stopped = false

    /** Opens it by the mail screen's rules when that is mounted, as a banner's Open does. */
    const open = (target: PushTarget) => {
      const opener = currentMailOpener()
      if (opener) {
        opener(target)
        return
      }
      latest.current.setActiveAccountId(target.accountId)
      void latest.current.navigate(mailPath(target.folder, target.uid ?? null))
    }

    // The stored target is taken even when the message carries one, so a reload doesn't open it again;
    // the message's is the fallback for a worker that couldn't store it.
    const take = (posted: PushTarget | null) => {
      takePushTarget().then(
        (stored) => {
          const target = stored ?? posted
          if (!stopped && target !== null) open(target)
        },
        (error: unknown) => {
          console.warn('Reading the message to open failed', error)
          if (!stopped && posted !== null) open(posted)
        },
      )
    }

    const onMessage = (event: MessageEvent) => {
      const data: unknown = event.data
      if (typeof data !== 'object' || data === null || !('type' in data) || data.type !== 'open') return
      const posted = 'target' in data && isPushTarget(data.target) ? data.target : null
      take(posted)
    }

    take(null)
    navigator.serviceWorker.addEventListener('message', onMessage)
    return () => {
      stopped = true
      navigator.serviceWorker.removeEventListener('message', onMessage)
    }
  }, [accountsKnown])
}
