/**
 * Route guards reading `useSession` (research.md §2): `ProtectedRoute` gates any
 * route that requires an authenticated session; `AdminRoute` additionally requires
 * `isAdministrator` (FR-019). Neither performs its own network call — both trust the
 * single bootstrap `SessionProvider` already issued.
 */
import type { ReactNode } from 'react'
import { Navigate, useLocation } from 'react-router'
import { useSession } from '@/hooks/use-session'

/** Neutral loading state shown while the session bootstrap call is in flight, per
 * research.md §2's "avoids a flash of unauthenticated content on page refresh." */
function SessionLoading() {
  return (
    <div className="flex h-svh items-center justify-center text-sm text-muted-foreground">
      Loading…
    </div>
  )
}

/**
 * `loading` renders a neutral loading state; `unauthenticated` redirects to
 * `/login?returnTo=<current path>` (FR-022); `authenticated` renders `children`.
 * `two-factor-pending` is not sufficient to unlock a protected route (data-model.md's
 * "no mail-viewing or account-management route reads this state as sufficient") — it
 * is treated the same as `unauthenticated` here, redirecting to `/login` so the
 * person can resume the challenge from the login screen.
 */
export function ProtectedRoute({ children }: { children: ReactNode }) {
  const { session } = useSession()
  const location = useLocation()

  if (session.status === 'loading') {
    return <SessionLoading />
  }

  if (session.status !== 'authenticated') {
    const returnTo = `${location.pathname}${location.search}`
    return <Navigate to={`/login?returnTo=${encodeURIComponent(returnTo)}`} replace />
  }

  return <>{children}</>
}

/**
 * Wraps `ProtectedRoute`'s authenticated check and additionally requires
 * `isAdministrator`. A non-administrator authenticated session is redirected to the
 * mailbox root (`/`) rather than `/login`, since they ARE authenticated, just not
 * authorized for this specific route (FR-019's "genuinely inaccessible, not merely
 * hidden" — enforced here as UX; real enforcement remains server-side).
 */
export function AdminRoute({ children }: { children: ReactNode }) {
  return (
    <ProtectedRoute>
      <AdminGate>{children}</AdminGate>
    </ProtectedRoute>
  )
}

function AdminGate({ children }: { children: ReactNode }) {
  const { session } = useSession()

  if (session.status === 'authenticated' && session.isAdministrator) {
    return <>{children}</>
  }

  return <Navigate to="/" replace />
}
