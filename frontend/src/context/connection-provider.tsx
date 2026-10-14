import { useCallback, useEffect, useMemo, useRef, useState, useSyncExternalStore, type ReactNode } from 'react'
import {
  AppConnectionContext,
  MailConnectionContext,
  useAppConnection,
  type AppConnectionValue,
  type MailConnectionValue,
} from '@/context/connection-context'

function subscribeOnline(onChange: () => void): () => void {
  window.addEventListener('online', onChange)
  window.addEventListener('offline', onChange)
  return () => {
    window.removeEventListener('online', onChange)
    window.removeEventListener('offline', onChange)
  }
}

function getOffline(): boolean {
  return !navigator.onLine
}

/** App-wide connection state. Mount once above the routes, with the banner. */
export function ConnectionProvider({ children }: { children: ReactNode }) {
  const offline = useSyncExternalStore(subscribeOnline, getOffline)
  const [imapioDown, setImapioDown] = useState(false)
  const [mailDown, setMailDown] = useState(false)
  const value = useMemo<AppConnectionValue>(
    () => ({ offline, imapioDown, mailDown, setImapioDown, setMailDown }),
    [offline, imapioDown, mailDown],
  )
  return <AppConnectionContext value={value}>{children}</AppConnectionContext>
}

/**
 * The shown account's handle on `mailDown`. Mount inside the account-keyed mailbox:
 * unmounting clears `mailDown`, and its setter is ignored once unmounted.
 */
export function MailConnectionProvider({ children }: { children: ReactNode }) {
  const { mailDown, setMailDown: setAppMailDown } = useAppConnection()
  const mounted = useRef(false)

  useEffect(() => {
    mounted.current = true
    return () => {
      mounted.current = false
      setAppMailDown(false)
    }
  }, [setAppMailDown])

  const setMailDown = useCallback(
    (down: boolean) => {
      if (mounted.current) setAppMailDown(down)
    },
    [setAppMailDown],
  )
  const value = useMemo<MailConnectionValue>(() => ({ mailDown, setMailDown }), [mailDown, setMailDown])
  return <MailConnectionContext value={value}>{children}</MailConnectionContext>
}
