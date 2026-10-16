/**
 * `/login` route: renders `TwoFactorChallenge` while `session-context.tsx`'s state is
 * `two-factor-pending` (FR-006's second step), `LoginForm` otherwise — including
 * while `authenticated` (a person navigating back to `/login` mid-session sees the
 * form rather than a blank screen; `ProtectedRoute` is what actually keeps them out
 * of protected content, not this screen) (FR-002, FR-003).
 *
 * When the second step is cancelled server-side (429 `too_many_attempts`, spec 016),
 * its message is carried back to the password step.
 */
import { useState } from 'react'
import { LoginForm } from '@/components/login-form'
import { TwoFactorChallenge } from '@/components/two-factor-challenge'
import { useSession } from '@/hooks/use-session'

export function LoginScreen() {
  const { session } = useSession()
  // The cancelled second step's token and message, shown at the password step.
  const [cancelled, setCancelled] = useState<{ token: string; message: string } | null>(null)

  if (session.status === 'two-factor-pending') {
    const token = session.pendingLoginToken
    // A new second step: an earlier cancellation's message no longer applies.
    if (cancelled !== null && cancelled.token !== token) setCancelled(null)
    return (
      <TwoFactorChallenge
        pendingLoginToken={token}
        onSignInCancelled={(message) => setCancelled({ token, message })}
      />
    )
  }

  return <LoginForm initialError={cancelled?.message ?? null} />
}
