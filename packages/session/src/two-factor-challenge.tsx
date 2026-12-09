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
 *
 * What it asks for follows the first step's `factors`: an authenticator code, a recovery code ("Use a
 * recovery code") and, when a passkey is offered, "Use a passkey", which asks the browser at once. Without
 * `factors` (an older answer, or a provider sign-in) one field takes either code.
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
import type { PasskeyCredential, PasskeyRequestOptions, SecondFactorKind } from '@eigenpost/api/types'
import { UnavailableIf } from '@eigenpost/ui/components/unavailable'
import { tooManyAttemptsText } from './sign-in-messages'
import { getPasskey, passkeyCancelled, passkeysAvailable } from './passkey'

/** Which code the field asks for: either (an older answer), the app's or a recovery code. */
type CodeKind = 'either' | 'totp' | 'recovery'

export interface TwoFactorChallengeProps {
  pendingLoginToken: string
  /** What the person can use; absent: one field for either code. */
  factors?: SecondFactorKind[]
  /** The WebAuthn request options when a passkey is offered. */
  passkey?: PasskeyRequestOptions | null
  /** Called with the message to show at the password step when the server cancels the
   * pending sign-in (429 `too_many_attempts`), just before returning there. */
  onSignInCancelled?: (message: string) => void
}

export function TwoFactorChallenge({ pendingLoginToken, factors, passkey = null, onSignInCancelled }: TwoFactorChallengeProps) {
  const { setAuthenticated, setUnauthenticated } = useSession()
  const navigate = useNavigate()
  const [searchParams] = useSearchParams()
  const formId = useId()
  const t = useT()

  const hasTotp = factors === undefined || factors.includes('totp')
  const hasRecovery = factors === undefined || factors.includes('recovery')
  const passkeyOptions = factors?.includes('passkey') === true ? passkey : null
  const [codeKind, setCodeKind] = useState<CodeKind | null>(
    factors === undefined ? 'either' : hasTotp ? 'totp' : passkeyOptions !== null ? null : 'recovery',
  )
  const [code, setCode] = useState('')
  const [submitting, setSubmitting] = useState(false)
  const [errorMessage, setErrorMessage] = useState<string | null>(null)

  function chooseCode(next: CodeKind) {
    setCodeKind(next)
    setCode('')
    setErrorMessage(null)
  }

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    await complete(false, () => ({ pendingLoginToken, code: code.trim() }))
  }

  async function signInWithPasskey() {
    if (passkeyOptions === null) return
    const options = passkeyOptions
    await complete(true, async () => ({ pendingLoginToken, passkey: await getPasskey(options) }))
  }

  async function complete(
    withPasskey: boolean,
    proof: () =>
      | { pendingLoginToken: string; code: string }
      | Promise<{ pendingLoginToken: string; passkey: PasskeyCredential }>,
  ) {
    setErrorMessage(null)
    setSubmitting(true)

    try {
      await completeTwoFactorLogin(await proof())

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
      // The person closed the browser's prompt: nothing was tried.
      if (passkeyCancelled(err)) return
      // One generic rejection: never distinguish a wrong code from an
      // expired/invalid pending token.
      setErrorMessage(withPasskey ? t('auth.passkey.rejected') : t('auth.twoFactor.rejected'))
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

      {codeKind !== null && (
        <form id={formId} className="flex flex-col gap-3" onSubmit={(event) => void handleSubmit(event)}>
          <div className="flex flex-col gap-1.5">
            <Label htmlFor={`${formId}-code`}>
              {codeKind === 'totp'
                ? t('auth.twoFactor.appCode')
                : codeKind === 'recovery'
                  ? t('auth.twoFactor.recoveryCode')
                  : t('auth.twoFactor.code')}
            </Label>
            <Input
              key={codeKind}
              id={`${formId}-code`}
              required
              autoFocus
              className="font-mono tabular-nums"
              inputMode={codeKind === 'totp' ? 'numeric' : undefined}
              value={code}
              onChange={(event) => setCode(event.target.value)}
              disabled={submitting}
              autoComplete="one-time-code"
            />
          </div>
          <Button type="submit" disabled={submitting} className="mt-2 w-full">
            {submitting ? t('auth.twoFactor.submitting') : t('auth.twoFactor.submit')}
          </Button>
        </form>
      )}
      <div className="mt-3 flex flex-col gap-1">
        {passkeyOptions !== null && (
          <UnavailableIf reason={passkeysAvailable() ? undefined : t('auth.passkey.unsupported')}>
            <Button
              type="button"
              variant={codeKind === null ? 'default' : 'outline'}
              className="w-full"
              disabled={submitting}
              onClick={() => void signInWithPasskey()}
            >
              {t('auth.twoFactor.usePasskey')}
            </Button>
          </UnavailableIf>
        )}
        {hasRecovery && codeKind !== 'recovery' && codeKind !== 'either' && (
          <Button type="button" variant="link" disabled={submitting} onClick={() => chooseCode('recovery')}>
            {t('auth.twoFactor.useRecovery')}
          </Button>
        )}
        {hasTotp && codeKind === 'recovery' && (
          <Button type="button" variant="link" disabled={submitting} onClick={() => chooseCode('totp')}>
            {t('auth.twoFactor.useApp')}
          </Button>
        )}
        <Button type="button" variant="ghost" onClick={handleStartOver} disabled={submitting}>
          {t('auth.twoFactor.startOver')}
        </Button>
      </div>
    </AuthShell>
  )
}
