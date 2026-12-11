/**
 * The webmail's session: the shared one (`@eigenpost/session`) with what the webmail adds. Signing in
 * names the local mail cache's owner and keeps an offline record; signing out empties the cache
 * before the sign-in screen shows, so nobody's mail stays on the device; with no answer at all the
 * record opens the app on the cached mail.
 *
 * It also holds the account the tab shows. The address doesn't name it, so it is kept per tab
 * (`lib/tab-account.ts`).
 */
import { createContext, useCallback, useContext, useEffect, useMemo, useState, type ReactNode } from 'react'
import { SessionProvider as SharedSessionProvider } from '@eigenpost/session/session-context'
import {
  SessionContext as SharedSessionContext,
  type SessionContextValue as SharedSessionContextValue,
  type SessionHooks,
} from '@eigenpost/session/session-state'
import { setCacheUser, wipeCaches } from '@/lib/mail-cache/db'
import { clearOfflineSession, readOfflineSession, writeOfflineSession } from '@/lib/offline-session'
import { rememberAccount, resolveAccount, setTabAccount } from '@/lib/tab-account'

export type { SessionState, SignedInUser } from '@eigenpost/session/session-state'

export interface SessionContextValue extends SharedSessionContextValue {
  /** The account this tab shows. `null` until `adoptAccounts` has seen the account list. */
  activeAccountId: string | null
  /** Switches the tab to `id`, and remembers it as this device's last-used account. */
  setActiveAccountId: (id: string | null) => void
  /** Given the person's accounts: keeps the tab's account while it is one of them, else
   * takes the tab's saved one, the device's last-used, or `primaryId`. */
  adoptAccounts: (accountIds: string[], primaryId: string | null) => void
}

export const SessionContext = createContext<SessionContextValue | undefined>(undefined)

/** `setupScreen`: the page protected routes show while a second factor must be set up. */
export function SessionProvider({ children, setupScreen }: { children: ReactNode; setupScreen?: ReactNode }) {
  const [activeAccountId, setActiveAccountState] = useState<string | null>(null)

  const hooks = useMemo<SessionHooks>(
    () => ({
      onSignedIn: (user) => {
        setCacheUser(user.userId)
        writeOfflineSession(user)
      },
      readOfflineRecord: () => {
        const record = readOfflineSession()
        return record === null
          ? null
          : { userId: record.userId, isAdministrator: record.isAdministrator, twoFactorEnabled: record.twoFactorEnabled }
      },
      onOfflineOpen: (user) => setCacheUser(user.userId),
      onSignedOut: () => {
        setActiveAccountState(null)
        clearOfflineSession()
        // Without IndexedDB there is nothing to wait for.
        if (typeof indexedDB === 'undefined') {
          setCacheUser(null)
          return
        }
        return wipeCaches()
      },
    }),
    [],
  )

  return (
    <SharedSessionProvider hooks={hooks} setupScreen={setupScreen}>
      <AccountLayer activeAccountId={activeAccountId} setActiveAccountState={setActiveAccountState}>
        {children}
      </AccountLayer>
    </SharedSessionProvider>
  )
}

function AccountLayer({
  children,
  activeAccountId,
  setActiveAccountState,
}: {
  children: ReactNode
  activeAccountId: string | null
  setActiveAccountState: (update: string | null | ((current: string | null) => string | null)) => void
}) {
  const shared = useContext(SharedSessionContext)
  if (shared === undefined) throw new Error('AccountLayer must be inside the shared SessionProvider')

  // Stable, so effects that switch account don't run again just because the session changed.
  const setActiveAccountId = useCallback(
    (id: string | null) => {
      if (id !== null) rememberAccount(id)
      setActiveAccountState(id)
    },
    [setActiveAccountState],
  )

  // An update from the current value, so an account set in the same render isn't overwritten by a
  // fallback computed before it.
  const adoptAccounts = useCallback(
    (accountIds: string[], primaryId: string | null) => {
      setActiveAccountState((current) =>
        current !== null && accountIds.includes(current) ? current : resolveAccount(accountIds, primaryId),
      )
    },
    [setActiveAccountState],
  )

  // A fallback account is recorded for the tab too, so a reload or a tab opened from this one keeps it.
  useEffect(() => {
    if (activeAccountId !== null) setTabAccount(activeAccountId)
  }, [activeAccountId])

  const value = useMemo<SessionContextValue>(
    () => ({ ...shared, activeAccountId, setActiveAccountId, adoptAccounts }),
    [shared, activeAccountId, setActiveAccountId, adoptAccounts],
  )

  return <SessionContext.Provider value={value}>{children}</SessionContext.Provider>
}
