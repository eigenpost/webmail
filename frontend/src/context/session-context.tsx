/**
 * `SessionProvider` owns the app-wide "am I logged in" state, per
 * specs/004-account-management-frontend/data-model.md's `SessionState` union and
 * transition table. It bootstraps by calling `getSession` once on mount (research.md
 * §2), again only when an `unreachable` session's `retry` is used, and exposes setters that later phases' login-form/two-factor-
 * challenge/account-switcher components call to drive the remaining transitions
 * (`unauthenticated -> two-factor-pending`, `-> authenticated`, `authenticated ->
 * unauthenticated`, etc.) — this module itself only performs the bootstrap call.
 *
 * Also owns keeping `lib/api.ts`'s module-level access-token store in sync with this
 * React state (per the access-token hardening amendment): calls `setAccessToken` on
 * every successful/failed `getSession` bootstrap and on `setUnauthenticated`, and
 * registers itself via `setSessionRefreshHandlers` so `authorizedFetch`'s silent
 * refresh-on-401 logic elsewhere in `lib/api.ts` can update this state too.
 */
import { createContext, useCallback, useEffect, useMemo, useState, type ReactNode } from 'react'
import { ApiError, getSession, setAccessToken, setSessionRefreshHandlers } from '@/lib/api'
import { clearSignedInBrand } from '@/lib/brand'
import { setCacheUser, wipeCaches } from '@/lib/mail-cache/db'
import { clearOfflineSession, readOfflineSession, writeOfflineSession } from '@/lib/offline-session'
import { rememberAccount, resolveAccount, setTabAccount } from '@/lib/tab-account'

export type SessionState =
  | { status: 'loading' }
  /** The session check failed for a reason other than a 401 (offline, 5xx): the
   * session may still be valid, so this is not sign-in. `retry` checks again. */
  | { status: 'unreachable'; retry: () => void }
  | { status: 'unauthenticated' }
  | { status: 'two-factor-pending'; pendingLoginToken: string }
  | {
      status: 'authenticated'
      userId: string
      isAdministrator: boolean
      twoFactorEnabled: boolean
      /** Opened from the last check's record because Imapio didn't answer: mail paints
       * from the local cache until a check succeeds. */
      offline?: true
    }

export interface SessionContextValue {
  session: SessionState
  /** The account this tab shows. The address doesn't name it, so it is kept per tab
   * (`lib/tab-account.ts`). `null` until `adoptAccounts` has seen the account list. */
  activeAccountId: string | null
  /** Transitions `session` to `authenticated` (login success, or 2FA completion). */
  setAuthenticated: (userId: string, isAdministrator: boolean, twoFactorEnabled: boolean) => void
  /** Transitions `session` to `two-factor-pending` (login's first step returned
   * `status: 'two_factor_required'`). */
  setTwoFactorPending: (pendingLoginToken: string) => void
  /** Transitions `session` to `unauthenticated` (logout, pending-token rejection, or
   * any subsequent request discovering a 401). */
  setUnauthenticated: () => void
  /** Switches the tab to `id`, and remembers it as this device's last-used account. */
  setActiveAccountId: (id: string | null) => void
  /** Given the person's accounts: keeps the tab's account while it is one of them, else
   * takes the tab's saved one, the device's last-used, or `primaryId`. */
  adoptAccounts: (accountIds: string[], primaryId: string | null) => void
  /** Updates only the `authenticated` session's `twoFactorEnabled` flag in place —
   * called by `security-settings.tsx` after a successful enroll/disable so
   * `two-factor-challenge.tsx` (via a fresh `getSession` on the next login) reflects
   * the current state without requiring a full re-authentication round-trip. A no-op
   * if `session.status` isn't currently `authenticated` (defensive; this setter is
   * only ever called from an already-authenticated settings screen). */
  setTwoFactorEnabled: (enabled: boolean) => void
}

export const SessionContext = createContext<SessionContextValue | undefined>(undefined)

/** Nobody is signed in: the local mail cache goes before the sign-in screen shows (specs/024
 * SC-006). Without IndexedDB there is nothing to wait for. */
function endSession(setSession: (update: (previous: SessionState) => SessionState) => void) {
  clearSignedInBrand()
  clearOfflineSession()
  if (typeof indexedDB === 'undefined') {
    setCacheUser(null)
    setSession(() => ({ status: 'unauthenticated' }))
    return
  }
  setSession(() => ({ status: 'loading' }))
  void wipeCaches().then(() => {
    setSession((previous) => (previous.status === 'loading' ? { status: 'unauthenticated' } : previous))
  })
}

export function SessionProvider({ children }: { children: ReactNode }) {
  const [session, setSession] = useState<SessionState>({ status: 'loading' })
  const [activeAccountId, setActiveAccountState] = useState<string | null>(null)
  // Bumped by an `unreachable` session's `retry` to run the bootstrap again.
  const [bootstrapAttempt, setBootstrapAttempt] = useState(0)

  // Registers with api.ts's module-level refresh-handler mechanism (see
  // lib/api.ts's `setSessionRefreshHandlers` doc comment) so a silent token refresh
  // happening deep inside an `authorizedFetch` call elsewhere in the app can still
  // update this provider's React state — either refreshing `isAdministrator`/
  // `twoFactorEnabled` in place, or discovering the session is altogether gone and
  // transitioning to `unauthenticated`.
  useEffect(() => {
    setSessionRefreshHandlers({
      onRefreshed: (refreshedSession) => {
        setSession((prev) =>
          prev.status === 'authenticated'
            ? {
                ...prev,
                isAdministrator: refreshedSession.isAdministrator,
                twoFactorEnabled: refreshedSession.twoFactorEnabled,
              }
            : prev,
        )
      },
      onExpired: () => {
        setAccessToken(null)
        endSession(setSession)
        setActiveAccountState(null)
      },
    })

    return () => {
      setSessionRefreshHandlers(null)
    }
  }, [])

  useEffect(() => {
    let cancelled = false

    getSession()
      .then((response) => {
        if (cancelled) return
        setAccessToken(response.accessToken)
        setCacheUser(response.userId)
        writeOfflineSession({
          userId: response.userId,
          isAdministrator: response.isAdministrator,
          twoFactorEnabled: response.twoFactorEnabled,
        })
        setSession({
          status: 'authenticated',
          userId: response.userId,
          isAdministrator: response.isAdministrator,
          twoFactorEnabled: response.twoFactorEnabled,
        })
      })
      .catch((err: unknown) => {
        if (cancelled) return
        setAccessToken(null)
        if (err instanceof ApiError && err.status === 401) {
          endSession(setSession)
          return
        }
        // No answer at all (offline): the last check's record opens the app on the cached mail.
        const record = err instanceof TypeError ? readOfflineSession() : null
        if (record !== null) {
          setCacheUser(record.userId)
          setSession({
            status: 'authenticated',
            userId: record.userId,
            isAdministrator: record.isAdministrator,
            twoFactorEnabled: record.twoFactorEnabled,
            offline: true,
          })
          return
        }
        // Any other failure (5xx) says nothing about the session: protected content stays
        // closed, but the person is offered a retry instead of being sent to sign in. An app
        // already open on cached mail stays so: the network is back but Imapio isn't yet.
        setSession((previous) =>
          previous.status === 'authenticated' && previous.offline === true
            ? previous
            : {
                status: 'unreachable',
                retry: () => {
                  setSession({ status: 'loading' })
                  setBootstrapAttempt((n) => n + 1)
                },
              },
        )
      })

    return () => {
      cancelled = true
    }
  }, [bootstrapAttempt])

  // Opened offline: once the network is back, the real check decides (a 401 ends the session).
  const offline = session.status === 'authenticated' && session.offline === true
  useEffect(() => {
    if (!offline) return
    const recheck = () => setBootstrapAttempt((n) => n + 1)
    // Coming back into view checks too: after a server error the network is already online,
    // so no further `online` event comes.
    const onVisible = () => {
      if (document.visibilityState === 'visible') recheck()
    }
    window.addEventListener('online', recheck)
    document.addEventListener('visibilitychange', onVisible)
    return () => {
      window.removeEventListener('online', recheck)
      document.removeEventListener('visibilitychange', onVisible)
    }
  }, [offline])

  // Stable, so effects that switch account don't run again just because the session changed.
  const setActiveAccountId = useCallback((id: string | null) => {
    if (id !== null) rememberAccount(id)
    setActiveAccountState(id)
  }, [])

  // An update from the current value, so an account set by an old address in the same render isn't
  // overwritten by a fallback computed before it.
  const adoptAccounts = useCallback((accountIds: string[], primaryId: string | null) => {
    setActiveAccountState((current) =>
      current !== null && accountIds.includes(current) ? current : resolveAccount(accountIds, primaryId),
    )
  }, [])

  // A fallback account is recorded for the tab too, so a reload or a tab opened from this one keeps it.
  useEffect(() => {
    if (activeAccountId !== null) setTabAccount(activeAccountId)
  }, [activeAccountId])

  const value = useMemo<SessionContextValue>(
    () => ({
      session,
      activeAccountId,
      setAuthenticated: (userId, isAdministrator, twoFactorEnabled) => {
        setCacheUser(userId)
        writeOfflineSession({ userId, isAdministrator, twoFactorEnabled })
        setSession({ status: 'authenticated', userId, isAdministrator, twoFactorEnabled })
      },
      setTwoFactorPending: (pendingLoginToken) => {
        setSession({ status: 'two-factor-pending', pendingLoginToken })
      },
      setUnauthenticated: () => {
        setAccessToken(null)
        endSession(setSession)
        setActiveAccountState(null)
      },
      setActiveAccountId,
      adoptAccounts,
      setTwoFactorEnabled: (enabled) => {
        setSession((prev) => (prev.status === 'authenticated' ? { ...prev, twoFactorEnabled: enabled } : prev))
      },
    }),
    [session, activeAccountId, setActiveAccountId, adoptAccounts],
  )

  return <SessionContext.Provider value={value}>{children}</SessionContext.Provider>
}
