/** The session's shape, its context and what an app can hook into (`SessionProvider`). */
import { createContext } from 'react'

/** Who is signed in. */
export interface SignedInUser {
  userId: string
  isAdministrator: boolean
  twoFactorEnabled: boolean
}

export type SessionState =
  | { status: 'loading' }
  /** The session check failed for a reason other than a 401 (offline, 5xx): the
   * session may still be valid, so this is not sign-in. `retry` checks again. */
  | { status: 'unreachable'; retry: () => void }
  | { status: 'unauthenticated' }
  | { status: 'two-factor-pending'; pendingLoginToken: string }
  | (SignedInUser & {
      status: 'authenticated'
      /** Opened from the last check's record because Eigenpost didn't answer: the app paints
       * from its local copy until a check succeeds. */
      offline?: true
    })

export interface SessionContextValue {
  session: SessionState
  /** Transitions `session` to `authenticated` (login success, or 2FA completion). */
  setAuthenticated: (userId: string, isAdministrator: boolean, twoFactorEnabled: boolean) => void
  /** Transitions `session` to `two-factor-pending` (login's first step returned
   * `status: 'two_factor_required'`). */
  setTwoFactorPending: (pendingLoginToken: string) => void
  /** Transitions `session` to `unauthenticated` (logout, pending-token rejection, or
   * any subsequent request discovering a 401). */
  setUnauthenticated: () => void
  /** Updates only the `authenticated` session's `twoFactorEnabled` flag in place, after
   * two-factor is turned on or off. A no-op unless `authenticated`. */
  setTwoFactorEnabled: (enabled: boolean) => void
}

/** What an app does as the session changes. Each is optional. */
export interface SessionHooks {
  /** Someone is signed in: a session check answered, or a sign-in finished. */
  onSignedIn?: (user: SignedInUser) => void
  /** Eigenpost didn't answer the session check at all: the last check's record, to open on, or null. */
  readOfflineRecord?: () => SignedInUser | null
  /** The app opened from `readOfflineRecord`'s record. */
  onOfflineOpen?: (user: SignedInUser) => void
  /** Nobody is signed in any more. A promise holds the sign-in screen back until it settles,
   * so nobody's data stays on the device. */
  onSignedOut?: () => Promise<void> | void
}

export const SessionContext = createContext<SessionContextValue | undefined>(undefined)
