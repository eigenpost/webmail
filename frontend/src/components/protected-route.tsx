/**
 * `ProtectedRoute` gates any route that requires an authenticated session, reading
 * `useSession` (research.md §2). It performs no network call of its own — it trusts
 * the single bootstrap `SessionProvider` already issued. (The former `AdminRoute`,
 * which additionally required `isAdministrator` for the standalone `/admin` route,
 * is gone along with that route — `settings-view.tsx`'s Recovery tab is now gated
 * inline on `session.isAdministrator` instead, since it's one section of the
 * `/settings` page rather than its own destination.)
 */
import type { ReactNode } from 'react'
import { Navigate, useLocation } from 'react-router'
import { Skeleton } from '@/components/ui/skeleton'
import { useSession } from '@/hooks/use-session'

/** Neutral loading state shown while the session bootstrap call is in flight, per
 * research.md §2's "avoids a flash of unauthenticated content on page refresh." Kept
 * to a single centered mark rather than a layout-shaped skeleton: at this point the
 * destination (login, mailbox, settings) isn't known yet, so there's no real shape to
 * mimic. */
function SessionLoading() {
  return (
    <div className="flex h-svh items-center justify-center" role="status">
      <span className="sr-only">Loading…</span>
      <Skeleton className="size-10 rounded-lg" />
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
