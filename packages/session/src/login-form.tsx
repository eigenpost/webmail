/**
 * `LoginForm` signs in with email and password only; the
 * backend finds the mail servers. Errors stay inline: `invalid_credentials` is one
 * generic message, `too_many_attempts` says when to retry (from `Retry-After`).
 * `initialError` carries a message from a cancelled 2FA step (`LoginScreen`).
 *
 * On `two_factor_required`, transitions `session-context.tsx` to `two-factor-pending`
 * (`TwoFactorChallenge` then takes over). On `ok`, fetches the full session (the login
 * result lacks `isAdministrator`/`twoFactorEnabled`), transitions to `authenticated` and
 * navigates to the `returnTo` query param if present or `/` otherwise.
 *
 * Both provider buttons sit under the form, one that can't sign in here (not set up, or not allowed
 * on this host) disabled with the reason. An address that belongs to a provider that may sign in here
 * (`useProviderMatch`) swaps the password field for that provider's button, and submitting the form
 * then starts that provider's sign-in.
 *
 * When the operator turns the human check on, the password sign-in waits for a Turnstile token and
 * sends it; every answer spends it, so the widget is reset after each.
 *
 * When the bundled server takes passkeys, "Sign in with a passkey" skips the address and password; in a
 * browser without passkeys it stays, disabled, saying so. A sign-in that answers `setupRequired` is
 * signed in, and the protected pages show the second factor's setup until one is added.
 */
import { safeReturnTo } from './return-to'
import { useId, useState, type FormEvent } from 'react'
import { Link, useNavigate, useSearchParams } from 'react-router'
import { AuthShell } from './auth-shell'
import { ProviderButton, ProviderButtons } from './provider-buttons'
import { Button, buttonVariants } from '@eigenpost/ui/components/button'
import { Input } from '@eigenpost/ui/components/input'
import { Label } from '@eigenpost/ui/components/label'
import { Notice } from '@eigenpost/ui/components/notice'
import { useSession } from './use-session'
import { useProviderMatch, useSignInProviders } from './use-sign-in-providers'
import { signInReason, startProviderFlow } from './provider-sign-in'
import { useT, type Translate } from '@eigenpost/i18n'
import { ApiError, completePasskeySignIn, getSession, login, setAccessToken, startPasskeySignIn } from '@eigenpost/api'
import type { LoginRequest } from '@eigenpost/api/types'
import { UnavailableIf } from '@eigenpost/ui/components/unavailable'
import { getPasskey, passkeyCancelled, passkeysAvailable } from './passkey'
import { tooManyAttemptsText } from './sign-in-messages'
import { HumanCheck, HumanCheckStatus } from './human-check'
import { useHumanCheck } from './use-human-check'

const initialFormState = { email: '', password: '' }

function loginErrorText(err: unknown, t: Translate): string {
  if (err instanceof ApiError) {
    switch (err.code) {
      case 'invalid_credentials':
        return t('auth.login.wrongCredentials')
      case 'too_many_attempts':
        return tooManyAttemptsText(err.retryAfterSeconds)
      case 'imap_unavailable':
        return t('auth.errors.serverUnreachable')
      case 'administrator_required':
        return t('auth.errors.administratorRequired')
      case 'human_check_failed':
        return t('auth.humanCheck.failed')
    }
  }
  return t('auth.errors.signInFailed')
}

/** The sentence with the address as a link where the language puts it. */
function SignInAt({ t, href }: { t: Translate; href: string }) {
  const [before, after = ''] = t('auth.login.signInAt').split('{{link}}')
  return (
    <>
      {before}
      <a href={href} className="underline">
        {href.replace(/^https?:\/\//, '')}
      </a>
      {after}
    </>
  )
}

export interface LoginFormProps {
  /** Shown until the next submit: why the user is back at this step (a cancelled 2FA step). */
  initialError?: string | null
  /** Where this mailbox signs in, when a provider sign-in came back with `wrong_address`. */
  initialSignInAt?: string | null
  /** Offers "Forgot password?": the app has the screens for it. */
  forgotPassword?: boolean
  /** Offers signing in through Google and Microsoft; the admin app takes only its own mailboxes. */
  providers?: boolean
}

export function LoginForm({
  initialError = null,
  initialSignInAt = null,
  forgotPassword = true,
  providers = true,
}: LoginFormProps = {}) {
  const { setAuthenticated, setTwoFactorPending } = useSession()
  const navigate = useNavigate()
  const [searchParams] = useSearchParams()
  const formId = useId()
  const t = useT()

  const [form, setForm] = useState(initialFormState)
  const [submitting, setSubmitting] = useState(false)
  const [passkeyBusy, setPasskeyBusy] = useState(false)
  const [errorMessage, setErrorMessage] = useState<string | null>(initialError)
  const [signInAt, setSignInAt] = useState<string | null>(initialSignInAt)
  const options = useSignInProviders()
  const siteKey = options?.turnstile?.siteKey ?? null
  const humanCheck = useHumanCheck(siteKey)
  // Only a provider that may sign in here takes over; one that can't leaves the password, its button disabled.
  const match = useProviderMatch(form.email, options?.providers ?? null)
  const matched =
    providers && match !== null && options !== null && signInReason(match.provider, options) === undefined ? match.provider : null

  /** The sign-in answered `ok`: fetches the full session (see module doc comment) and goes on. */
  async function signedIn(setupRequired: boolean) {
    const session = await getSession()
    setAccessToken(session.accessToken)
    setAuthenticated(session.userId, session.isAdministrator, session.twoFactorEnabled, setupRequired)
    navigate(safeReturnTo(searchParams.get('returnTo')), { replace: true })
  }

  async function signInWithPasskey() {
    setErrorMessage(null)
    setSignInAt(null)
    setPasskeyBusy(true)
    try {
      const { options: request, passkeyToken } = await startPasskeySignIn()
      const passkey = await getPasskey(request)
      const result = await completePasskeySignIn({ passkeyToken, passkey })
      // A passkey is the second factor itself; a second step can't follow.
      if (result.status === 'ok') await signedIn(result.setupRequired === true)
    } catch (err) {
      if (passkeyCancelled(err)) return
      const code = err instanceof ApiError ? err.code : undefined
      setErrorMessage(
        code === 'invalid_credentials'
          ? t('auth.passkey.rejected')
          : code === 'not_supported'
            ? t('auth.passkey.notOffered')
            : loginErrorText(err, t),
      )
    } finally {
      setPasskeyBusy(false)
    }
  }

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (matched !== null) {
      startProviderFlow(matched, { intent: 'signin', email: form.email })
      return
    }
    // Enter in a field submits even while the button waits for the check.
    if (humanCheck.waiting) return
    setErrorMessage(null)
    setSignInAt(null)
    setSubmitting(true)

    const request: LoginRequest = { email: form.email.trim(), password: form.password }
    if (humanCheck.token !== undefined) request.turnstileToken = humanCheck.token

    try {
      const result = await login(request)

      if (result.status === 'two_factor_required') {
        setTwoFactorPending(result.pendingLoginToken, { factors: result.factors, passkey: result.passkey, emailHint: result.emailHint })
        return
      }

      await signedIn(result.setupRequired === true)
    } catch (err) {
      if (err instanceof ApiError && err.code === 'wrong_address' && err.signInAt) setSignInAt(err.signInAt)
      else setErrorMessage(loginErrorText(err, t))
    } finally {
      humanCheck.renew()
      setSubmitting(false)
    }
  }

  return (
    <AuthShell title={t('auth.actions.signIn')}>
      {signInAt !== null && (
        <Notice tone="neutral" className="mb-4">
          <SignInAt t={t} href={signInAt} />
        </Notice>
      )}
      {errorMessage && (
        <Notice tone="danger" className="mb-4">
          {errorMessage}
        </Notice>
      )}

      <form id={formId} className="flex flex-col gap-3" onSubmit={handleSubmit}>
        <div className="flex flex-col gap-1.5">
          <Label htmlFor={`${formId}-email`}>{t('auth.fields.email')}</Label>
          <Input
            id={`${formId}-email`}
            type="email"
            required
            value={form.email}
            onChange={(event) => setForm((prev) => ({ ...prev, email: event.target.value }))}
            disabled={submitting}
            autoComplete="username"
          />
        </div>
        {matched !== null ? (
          <ProviderButton
            provider={matched}
            intent="signin"
            email={form.email}
            variant="default"
            className="mt-2 w-full"
          />
        ) : (
          <>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor={`${formId}-password`}>{t('auth.fields.password')}</Label>
              <Input
                id={`${formId}-password`}
                type="password"
                required
                value={form.password}
                onChange={(event) => setForm((prev) => ({ ...prev, password: event.target.value }))}
                disabled={submitting}
                autoComplete="current-password"
              />
            </div>

            {siteKey !== null && <HumanCheck siteKey={siteKey} action="sign-in" {...humanCheck.widget} />}
            <Button
              type="submit"
              disabled={submitting || humanCheck.waiting}
              aria-describedby={humanCheck.waiting ? `${formId}-check` : undefined}
              className="mt-2 w-full"
            >
              {submitting ? t('auth.actions.signingIn') : t('auth.actions.signIn')}
            </Button>
            <HumanCheckStatus id={`${formId}-check`} state={humanCheck} />
          </>
        )}
      </form>
      {matched === null && options?.passkeys === true && (
        <UnavailableIf reason={passkeysAvailable() ? undefined : t('auth.passkey.unsupported')}>
          <Button
            type="button"
            variant="outline"
            className="mt-3 w-full"
            disabled={submitting || passkeyBusy}
            onClick={() => void signInWithPasskey()}
          >
            {passkeyBusy ? t('auth.passkey.waiting') : t('auth.passkey.signIn')}
          </Button>
        </UnavailableIf>
      )}
      {matched === null && (
        <>
          {providers && options !== null && (
            <div className="mt-4">
              <ProviderButtons
                reasonFor={(provider) => signInReason(provider, options)}
                hideUnavailable
                intent="signin"
                email={form.email}
                disabled={submitting}
              />
            </div>
          )}
          {forgotPassword && (
            <Link to="/forgot-password" className={buttonVariants({ variant: 'link', className: 'mt-2 w-full' })}>
              {t('auth.login.forgotPassword')}
            </Link>
          )}
        </>
      )}
    </AuthShell>
  )
}
