/**
 * `TwoFactorChallenge` is the second login step shown once `session-context.tsx`'s
 * `session` is `two-factor-pending` — collects a verification (or recovery)
 * code and calls `completeTwoFactorLogin` with the `pendingLoginToken` already held
 * in session state. On success, transitions to `authenticated` (fetching the full
 * `SessionResponse` first, for the same reason documented in `login-form.tsx`'s
 * module doc comment — `LoginResult`'s `ok` case only carries `userId`). On failure,
 * shows one generic rejection message, as the password step does — never distinguishing "wrong code" from "expired token." An expired/
 * rejected pending token does not itself force a return to the login form (the
 * person may simply retry the code); `data-model.md`'s `two-factor-pending ->
 * unauthenticated` transition is left to `ProtectedRoute`'s "treat two-factor-pending
 * like unauthenticated" behavior and `App.tsx`'s "start over" affordance rather than
 * an automatic transition on every failed attempt, since a mistyped code should not
 * discard the person's already-validated first factor. The exception is a 429
 * `too_many_attempts`: the server has cancelled the pending sign-in, so the
 * person goes back to the password step with the retry message.
 */
import { safeReturnTo } from './return-to'
import { useId, useState, type FormEvent } from 'react'
import { useNavigate, useSearchParams } from 'react-router'
import { AuthShell } from './auth-shell'
import { Button } from '@eigenpost/ui/components/button'
import { Input } from '@eigenpost/ui/components/input'
import { Label } from '@eigenpost/ui/components/label'
import { Notice } from '@eigenpost/ui/components/notice'
import { useSession } from './use-session'
import { useT } from '@eigenpost/i18n'
import { ApiError, completeTwoFactorLogin, getSession, setAccessToken } from '@eigenpost/api'
import { tooManyAttemptsText } from './sign-in-messages'

export interface TwoFactorChallengeProps {
  pendingLoginToken: string
  /** Called with the message to show at the password step when the server cancels the
   * pending sign-in (429 `too_many_attempts`), just before returning there. */
  onSignInCancelled?: (message: string) => void
}

export function TwoFactorChallenge({ pendingLoginToken, onSignInCancelled }: TwoFactorChallengeProps) {
  const { setAuthenticated, setUnauthenticated } = useSession()
  const navigate = useNavigate()
  const [searchParams] = useSearchParams()
  const formId = useId()
  const t = useT()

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

      navigate(safeReturnTo(searchParams.get('returnTo')), { replace: true })
    } catch (err) {
      if (err instanceof ApiError && err.code === 'too_many_attempts') {
        // The server cancelled the pending sign-in: back to the password step.
        onSignInCancelled?.(tooManyAttemptsText(err.retryAfterSeconds))
        setUnauthenticated()
        return
      }
      if (err instanceof ApiError && err.code === 'administrator_required') {
        // An admin app's host: this person isn't one, and no session was made.
        onSignInCancelled?.(t('auth.errors.administratorRequired'))
        setUnauthenticated()
        return
      }
      // One generic rejection: never distinguish a wrong code from an
      // expired/invalid pending token.
      setErrorMessage(t('auth.twoFactor.rejected'))
    } finally {
      setSubmitting(false)
    }
  }

  function handleStartOver() {
    setUnauthenticated()
  }

  return (
    <AuthShell title={t('auth.twoFactor.title')}>
      {errorMessage && (
        <Notice tone="danger" className="mb-4">
          {errorMessage}
        </Notice>
      )}

      <form id={formId} className="flex flex-col gap-3" onSubmit={handleSubmit}>
        <div className="flex flex-col gap-1.5">
          <Label htmlFor={`${formId}-code`}>{t('auth.twoFactor.code')}</Label>
          <Input
            id={`${formId}-code`}
            required
            autoFocus
            className="font-mono tabular-nums"
            value={code}
            onChange={(event) => setCode(event.target.value)}
            disabled={submitting}
            autoComplete="one-time-code"
          />
        </div>
        <Button type="submit" disabled={submitting} className="mt-2 w-full">
          {submitting ? t('auth.twoFactor.submitting') : t('auth.twoFactor.submit')}
        </Button>
        <Button type="button" variant="ghost" onClick={handleStartOver} disabled={submitting}>
          {t('auth.twoFactor.startOver')}
        </Button>
      </form>
    </AuthShell>
  )
}
