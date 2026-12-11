/**
 * `ProtectedRoute` gates any route that requires an authenticated session, reading
 * `useSession`. It performs no network call of its own — it trusts
 * the single bootstrap `SessionProvider` already issued. (The former `AdminRoute`,
 * which additionally required `isAdministrator` for the standalone `/admin` route,
 * is gone along with that route — `settings-view.tsx`'s Recovery tab is now gated
 * inline on `session.isAdministrator` instead, since it's one section of the
 * `/settings` page rather than its own destination.)
 */
import { useState, type ReactNode } from 'react'
import { Navigate, useLocation } from 'react-router'
import { logout } from '@eigenpost/api'
import { Button } from '@eigenpost/ui/components/button'
import { Skeleton } from '@eigenpost/ui/components/skeleton'
import { AuthShell } from './auth-shell'
import { useSession } from './use-session'
import { useT } from '@eigenpost/i18n'

/** Neutral loading state shown while the session bootstrap call is in flight, per
 * so a refreshed page never flashes unauthenticated content. Kept
 * to a single centered mark rather than a layout-shaped skeleton: at this point the
 * destination (login, mailbox, settings) isn't known yet, so there's no real shape to
 * mimic. */
function SessionLoading() {
  const t = useT()
  return (
    <div className="flex h-app items-center justify-center" role="status">
      <span className="sr-only">{t('common.loading')}</span>
      <Skeleton className="size-10 rounded-lg" />
    </div>
  )
}

/** The session check could not reach the server (offline, 5xx); the session may
 * still be valid, so this offers a retry instead of sign-in. */
function SessionUnreachable({ onRetry }: { onRetry: () => void }) {
  const t = useT()
  return (
    <div className="flex h-app flex-col items-center justify-center gap-4" role="alert">
      <p className="text-sm text-muted-foreground">{t('auth.session.unreachable')}</p>
      <Button variant="outline" onClick={onRetry}>
        {t('auth.session.retry')}
      </Button>
    </div>
  )
}

/** A second factor must be set up and this app has no page for it (the admin app): it is set up in the
 * webmail. */
function SetUpElsewhere() {
  const t = useT()
  const { setUnauthenticated } = useSession()
  const [busy, setBusy] = useState(false)

  function signOut() {
    setBusy(true)
    logout()
      .catch((err: unknown) => console.warn('Signing out failed', err))
      .finally(() => {
        setBusy(false)
        setUnauthenticated()
      })
  }

  return (
    <AuthShell title={t('auth.setup.title')}>
      <p className="mb-4 text-sm text-muted-foreground">{t('auth.setup.inWebmail')}</p>
      <Button type="button" variant="outline" className="w-full" disabled={busy} onClick={signOut}>
        {t('auth.setup.signOut')}
      </Button>
    </AuthShell>
  )
}

/**
 * `loading` renders a neutral loading state; `unreachable` offers a retry; `unauthenticated` redirects to
 * `/login?returnTo=<current path>`; `authenticated` renders `children`, or the app's setup page while a
 * second factor must be set up first.
 * `two-factor-pending` is not sufficient to unlock a protected route (data-model.md's
 * "no mail-viewing or account-management route reads this state as sufficient") — it
 * is treated the same as `unauthenticated` here, redirecting to `/login` so the
 * person can resume the challenge from the login screen.
 */
export function ProtectedRoute({ children }: { children: ReactNode }) {
  const { session, setupScreen } = useSession()
  const location = useLocation()

  if (session.status === 'loading') {
    return <SessionLoading />
  }

  if (session.status === 'unreachable') {
    return <SessionUnreachable onRetry={session.retry} />
  }

  if (session.status !== 'authenticated') {
    const returnTo = `${location.pathname}${location.search}`
    return <Navigate to={`/login?returnTo=${encodeURIComponent(returnTo)}`} replace />
  }

  if (session.setupRequired === true) {
    return <>{setupScreen ?? <SetUpElsewhere />}</>
  }

  return <>{children}</>
}
