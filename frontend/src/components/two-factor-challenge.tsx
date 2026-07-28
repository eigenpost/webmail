/**
 * `TwoFactorChallenge` is the second login step shown once `session-context.tsx`'s
 * `session` is `two-factor-pending` (FR-006) — collects a verification (or recovery)
 * code and calls `completeTwoFactorLogin` with the `pendingLoginToken` already held
 * in session state. On success, transitions to `authenticated` (fetching the full
 * `SessionResponse` first, for the same reason documented in `login-form.tsx`'s
 * module doc comment — `LoginResult`'s `ok` case only carries `userId`). On failure,
 * shows one generic rejection message (FR-015 applies to the second factor too, per
 * auth-api.md) — never distinguishing "wrong code" from "expired token." An expired/
 * rejected pending token does not itself force a return to the login form (the
 * person may simply retry the code); `data-model.md`'s `two-factor-pending ->
 * unauthenticated` transition is left to `ProtectedRoute`'s "treat two-factor-pending
 * like unauthenticated" behavior and `App.tsx`'s "start over" affordance rather than
 * an automatic transition on every failed attempt, since a mistyped code should not
 * discard the person's already-validated first factor.
 */
import { useId, useState, type FormEvent } from 'react'
import { useNavigate, useSearchParams } from 'react-router'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { useSession } from '@/hooks/use-session'
import { completeTwoFactorLogin, getSession, setAccessToken } from '@/lib/api'

export interface TwoFactorChallengeProps {
  pendingLoginToken: string
}

export function TwoFactorChallenge({ pendingLoginToken }: TwoFactorChallengeProps) {
  const { setAuthenticated, setUnauthenticated } = useSession()
  const navigate = useNavigate()
  const [searchParams] = useSearchParams()
  const formId = useId()

  const [code, setCode] = useState('')
  const [submitting, setSubmitting] = useState(false)
  const [errorMessage, setErrorMessage] = useState<string | null>(null)

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setErrorMessage(null)
    setSubmitting(true)

    try {
      await completeTwoFactorLogin({ pendingLoginToken, code: code.trim() })

      const session = await getSession()
      setAccessToken(session.accessToken)
      setAuthenticated(session.userId, session.isAdministrator, session.twoFactorEnabled)

      const returnTo = searchParams.get('returnTo')
      navigate(returnTo && returnTo.startsWith('/') ? returnTo : '/', { replace: true })
    } catch {
      // FR-015 (generic rejection): never distinguish a wrong code from an
      // expired/invalid pending token.
      setErrorMessage("That code wasn't accepted. Please try again.")
    } finally {
      setSubmitting(false)
    }
  }

  function handleStartOver() {
    setUnauthenticated()
  }

  return (
    <div className="flex h-svh items-center justify-center">
      <div className="w-full max-w-sm">
        <h1 className="mb-2 text-center text-lg font-semibold">Two-factor verification</h1>
        <p className="mb-6 text-center text-sm text-muted-foreground">
          Enter the verification code from your authenticator app, or a recovery code.
        </p>

        {errorMessage && (
          <div role="alert" className="mb-4 rounded-lg bg-destructive/10 p-3 text-sm text-destructive">
            {errorMessage}
          </div>
        )}

        <form id={formId} className="flex flex-col gap-3" onSubmit={handleSubmit}>
          <div className="flex flex-col gap-1.5">
            <Label htmlFor={`${formId}-code`}>Verification or recovery code</Label>
            <Input
              id={`${formId}-code`}
              required
              autoFocus
              value={code}
              onChange={(event) => setCode(event.target.value)}
              disabled={submitting}
              autoComplete="one-time-code"
            />
          </div>
          <Button type="submit" disabled={submitting} className="mt-2">
            {submitting ? 'Verifying…' : 'Verify'}
          </Button>
          <Button type="button" variant="ghost" onClick={handleStartOver} disabled={submitting}>
            Start over
          </Button>
        </form>
      </div>
    </div>
  )
}
