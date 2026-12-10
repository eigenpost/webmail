/**
 * `SessionProvider` owns the app-wide "am I signed in" state: the `SessionState` union and its
 * transitions. It bootstraps by calling `getSession` once on mount, again only when an `unreachable`
 * session's `retry` is used, and exposes the setters the sign-in screens call for the remaining
 * transitions (`unauthenticated -> two-factor-pending`, `-> authenticated`, `authenticated ->
 * unauthenticated`, etc.).
 *
 * It also keeps the API client's (`@eigenpost/api`) access-token store in step with this state: it calls
 * `setAccessToken` on every bootstrap answer and on `setUnauthenticated`, and registers with
 * `setSessionRefreshHandlers` so a silent refresh-on-401 inside the client updates this state too.
 *
 * What an app does besides (the webmail's local mail cache and offline record) comes in through
 * `hooks`.
 */
import { useEffect, useMemo, useState, type ReactNode } from 'react'
import { ApiError, getSession, setAccessToken, setSessionRefreshHandlers, setSetupRequiredHandler } from '@eigenpost/api'
import { clearSignedInBrand } from './brand'
import { SessionContext, type SessionContextValue, type SessionHooks, type SessionState } from './session-state'

export type { SessionContextValue, SessionHooks, SessionState, SignedInUser, TwoFactorChallengeOptions } from './session-state'

/** `setupScreen`: what protected pages show while a second factor must be set up (see `ProtectedRoute`). */
export function SessionProvider({ children, hooks, setupScreen }: { children: ReactNode; hooks?: SessionHooks; setupScreen?: ReactNode }) {
  const [session, setSession] = useState<SessionState>({ status: 'loading' })
  // Bumped by an `unreachable` session's `retry` to run the bootstrap again.
  const [bootstrapAttempt, setBootstrapAttempt] = useState(0)
  // Read at the moment of use: an app's hooks never need to be stable.
  const [hooksRef] = useState<{ current: SessionHooks | undefined }>(() => ({ current: hooks }))
  useEffect(() => {
    hooksRef.current = hooks
  }, [hooks, hooksRef])

  /** Nobody is signed in: the app's own clean-up runs before the sign-in screen shows. */
  const [endSession] = useState(() => () => {
    clearSignedInBrand()
    const cleaning = hooksRef.current?.onSignedOut?.()
    if (cleaning === undefined) {
      setSession({ status: 'unauthenticated' })
      return
    }
    setSession({ status: 'loading' })
    void cleaning.then(() => {
      setSession((previous) => (previous.status === 'loading' ? { status: 'unauthenticated' } : previous))
    })
  })

  // Registers with the client's refresh handlers (see `setSessionRefreshHandlers`) so a silent token
  // refresh deep inside an `authorizedFetch` call can still update this state: refreshing
  // `isAdministrator`/`twoFactorEnabled` in place, or finding the session gone.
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
        endSession()
      },
    })

    return () => {
      setSessionRefreshHandlers(null)
    }
  }, [endSession])

  // Any request refused for a missing second factor sends the person to set one up.
  useEffect(() => {
    setSetupRequiredHandler(() => {
      setSession((prev) => (prev.status === 'authenticated' && prev.setupRequired !== true ? { ...prev, setupRequired: true } : prev))
    })
    return () => {
      setSetupRequiredHandler(null)
    }
  }, [])

  useEffect(() => {
    let cancelled = false

    getSession()
      .then((response) => {
        if (cancelled) return
        setAccessToken(response.accessToken)
        const user = {
          userId: response.userId,
          isAdministrator: response.isAdministrator,
          twoFactorEnabled: response.twoFactorEnabled,
        }
        hooksRef.current?.onSignedIn?.(user)
        setSession({ status: 'authenticated', ...user })
      })
      .catch((err: unknown) => {
        if (cancelled) return
        setAccessToken(null)
        if (err instanceof ApiError && err.status === 401) {
          endSession()
          return
        }
        // No answer at all (offline): the last check's record opens the app on its local copy.
        const record = err instanceof TypeError ? (hooksRef.current?.readOfflineRecord?.() ?? null) : null
        if (record !== null) {
          hooksRef.current?.onOfflineOpen?.(record)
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
        // already open on its local copy stays so: the network is back but Eigenpost isn't yet.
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
  }, [bootstrapAttempt, endSession, hooksRef])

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

  const value = useMemo<SessionContextValue>(
    () => ({
      session,
      setAuthenticated: (userId, isAdministrator, twoFactorEnabled, setupRequired) => {
        hooksRef.current?.onSignedIn?.({ userId, isAdministrator, twoFactorEnabled })
        setSession(
          setupRequired === true
            ? { status: 'authenticated', userId, isAdministrator, twoFactorEnabled, setupRequired: true }
            : { status: 'authenticated', userId, isAdministrator, twoFactorEnabled },
        )
      },
      setTwoFactorPending: (pendingLoginToken, challenge) => {
        setSession({ status: 'two-factor-pending', pendingLoginToken, factors: challenge?.factors, passkey: challenge?.passkey, emailHint: challenge?.emailHint })
      },
      setUnauthenticated: () => {
        setAccessToken(null)
        endSession()
      },
      setTwoFactorEnabled: (enabled) => {
        setSession((prev) => (prev.status === 'authenticated' ? { ...prev, twoFactorEnabled: enabled } : prev))
      },
      setupScreen,
    }),
    [session, endSession, hooksRef, setupScreen],
  )

  return <SessionContext.Provider value={value}>{children}</SessionContext.Provider>
}
