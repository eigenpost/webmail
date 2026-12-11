/**
 * `/login` route: renders `TwoFactorChallenge` while `session-context.tsx`'s state is
 * `two-factor-pending` (sign-in's second step), `LoginForm` otherwise — including
 * while `authenticated` (a person navigating back to `/login` mid-session sees the
 * form rather than a blank screen; `ProtectedRoute` is what actually keeps them out
 * of protected content, not this screen).
 *
 * When the second step is cancelled server-side (429 `too_many_attempts`),
 * its message is carried back to the password step.
 *
 * A provider sign-in comes back here as `?pending=<token>` (the user has Eigenpost's
 * two-factor: straight to the second step) or `?error=<code>` (shown on the form).
 * Both are taken out of the address once read, so a reload or a cancelled second step
 * doesn't replay them.
 */
import { useEffect, useState } from 'react'
import { useSearchParams } from 'react-router'
import { LoginForm } from './login-form'
import { TwoFactorChallenge } from './two-factor-challenge'
import { useSession } from './use-session'
import { providerErrorText } from './provider-sign-in'

/** `forgotPassword` and `providers`: what the sign-in form offers (see `LoginForm`). */
export function LoginScreen({ forgotPassword = true, providers = true }: { forgotPassword?: boolean; providers?: boolean } = {}) {
  const { session, setTwoFactorPending } = useSession()
  const [searchParams, setSearchParams] = useSearchParams()
  // The cancelled second step's token and message, shown at the password step.
  const [cancelled, setCancelled] = useState<{ token: string; message: string } | null>(null)
  // What a provider sign-in came back with, read once from the address.
  const [returned] = useState(() => {
    const code = searchParams.get('error')
    return {
      error: code === null ? null : providerErrorText(code),
      signInAt: code === 'wrong_address' ? searchParams.get('signInAt') : null,
    }
  })
  const pending = searchParams.get('pending')

  // Waits for the session check: its answer (signed out) would replace the second step.
  const settled = session.status !== 'loading'
  useEffect(() => {
    if (!settled) return
    if (pending === null && !searchParams.has('error')) return
    if (pending !== null && pending !== '') setTwoFactorPending(pending)
    setSearchParams(
      (params) => {
        const next = new URLSearchParams(params)
        next.delete('pending')
        next.delete('error')
        next.delete('signInAt')
        return next
      },
      { replace: true },
    )
  }, [settled, pending, searchParams, setSearchParams, setTwoFactorPending])

  if (session.status === 'two-factor-pending') {
    const token = session.pendingLoginToken
    // A new second step: an earlier cancellation's message no longer applies.
    if (cancelled !== null && cancelled.token !== token) setCancelled(null)
    return (
      <TwoFactorChallenge
        pendingLoginToken={token}
        factors={session.factors}
        passkey={session.passkey}
        emailHint={session.emailHint}
        onSignInCancelled={(message) => setCancelled({ token, message })}
      />
    )
  }

  // A provider sign-in that's about to become the second step: no form in between.
  if (pending !== null && pending !== '') return null

  return (
    <LoginForm
      initialError={cancelled?.message ?? returned.error}
      initialSignInAt={cancelled === null ? returned.signInAt : null}
      forgotPassword={forgotPassword}
      providers={providers}
    />
  )
}
