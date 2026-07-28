/**
 * `LoginForm` collects mailbox connection details (host, port, TLS mode, username,
 * password — FR-001) and calls `login`. On `two_factor_required`, transitions
 * `session-context.tsx` to `two-factor-pending` (`TwoFactorChallenge` then takes
 * over, per FR-006). On a direct `ok` result, transitions to `authenticated` and
 * navigates to the `returnTo` query param if present (FR-022) or `/` otherwise
 * (FR-002/FR-003).
 *
 * Implementation note on `LoginResult`'s `ok` case: `POST /api/v1/auth/login` only
 * returns `{status: 'ok', userId}` — it does not include `isAdministrator` or
 * `twoFactorEnabled` (those live on `SessionResponse`, not `LoginResult`, per
 * contracts/frontend-api.md). Rather than defaulting those fields to `false`/unknown
 * (which would misrender an administrator's own nav for one render cycle, and would
 * misreport `twoFactorEnabled` to `two-factor-settings.tsx` in a later phase), this
 * component calls `getSession()` immediately after a successful `login()` to obtain
 * the full `SessionResponse` before transitioning to `authenticated`. This costs one
 * extra round-trip on the direct-success login path but keeps `SessionState` always
 * fully and correctly populated, matching data-model.md's `authenticated` variant
 * shape exactly rather than approximating it.
 */
import { useId, useState, type FormEvent } from 'react'
import { useNavigate, useSearchParams } from 'react-router'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { useSession } from '@/hooks/use-session'
import { ApiError, getSession, login, setAccessToken } from '@/lib/api'
import type { LoginRequest } from '@/lib/api-types'

const initialFormState = {
  imapHost: '',
  imapPort: '993',
  imapTlsMode: 'tls' as LoginRequest['imapTlsMode'],
  imapUsername: '',
  imapPassword: '',
}

export function LoginForm() {
  const { setAuthenticated, setTwoFactorPending } = useSession()
  const navigate = useNavigate()
  const [searchParams] = useSearchParams()
  const formId = useId()

  const [form, setForm] = useState(initialFormState)
  const [submitting, setSubmitting] = useState(false)
  const [errorMessage, setErrorMessage] = useState<string | null>(null)

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setErrorMessage(null)
    setSubmitting(true)

    const request: LoginRequest = {
      imapHost: form.imapHost.trim(),
      imapPort: Number(form.imapPort),
      imapTlsMode: form.imapTlsMode,
      imapUsername: form.imapUsername.trim(),
      imapPassword: form.imapPassword,
    }

    try {
      const result = await login(request)

      if (result.status === 'two_factor_required') {
        setTwoFactorPending(result.pendingLoginToken)
        return
      }

      // result.status === 'ok' — fetch the full session (see module doc comment).
      const session = await getSession()
      setAccessToken(session.accessToken)
      setAuthenticated(session.userId, session.isAdministrator, session.twoFactorEnabled)

      const returnTo = searchParams.get('returnTo')
      navigate(returnTo && returnTo.startsWith('/') ? returnTo : '/', { replace: true })
    } catch (err) {
      if (err instanceof ApiError && err.code === 'imap_unavailable') {
        setErrorMessage('Your mail server could not be reached. Please try again shortly.')
      } else if (err instanceof ApiError && err.code === 'invalid_credentials') {
        // FR-004: one generic message, never revealing which field was wrong.
        setErrorMessage("We couldn't sign you in. Please check your details and try again.")
      } else {
        setErrorMessage("We couldn't sign you in. Please check your details and try again.")
      }
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <div className="flex h-svh items-center justify-center">
      <div className="w-full max-w-sm">
        <h1 className="mb-6 text-center text-lg font-semibold">Sign in to Imapio</h1>

        {errorMessage && (
          <div role="alert" className="mb-4 rounded-lg bg-destructive/10 p-3 text-sm text-destructive">
            {errorMessage}
          </div>
        )}

        <form id={formId} className="flex flex-col gap-3" onSubmit={handleSubmit}>
          <div className="flex flex-col gap-1.5">
            <Label htmlFor={`${formId}-host`}>Mail server host</Label>
            <Input
              id={`${formId}-host`}
              required
              value={form.imapHost}
              onChange={(event) => setForm((prev) => ({ ...prev, imapHost: event.target.value }))}
              disabled={submitting}
              autoComplete="off"
            />
          </div>
          <div className="flex flex-col gap-1.5">
            <Label htmlFor={`${formId}-port`}>Port</Label>
            <Input
              id={`${formId}-port`}
              type="number"
              required
              value={form.imapPort}
              onChange={(event) => setForm((prev) => ({ ...prev, imapPort: event.target.value }))}
              disabled={submitting}
            />
          </div>
          <div className="flex flex-col gap-1.5">
            <Label htmlFor={`${formId}-tls-mode`}>Security</Label>
            <select
              id={`${formId}-tls-mode`}
              className="h-8 w-full rounded-lg border border-input bg-transparent px-2.5 py-1 text-base outline-none focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/50 disabled:cursor-not-allowed disabled:opacity-50 md:text-sm"
              value={form.imapTlsMode}
              onChange={(event) =>
                setForm((prev) => ({
                  ...prev,
                  imapTlsMode: event.target.value as LoginRequest['imapTlsMode'],
                }))
              }
              disabled={submitting}
            >
              <option value="tls">TLS</option>
              <option value="starttls">STARTTLS</option>
              <option value="none">None</option>
            </select>
          </div>
          <div className="flex flex-col gap-1.5">
            <Label htmlFor={`${formId}-username`}>Username</Label>
            <Input
              id={`${formId}-username`}
              required
              value={form.imapUsername}
              onChange={(event) => setForm((prev) => ({ ...prev, imapUsername: event.target.value }))}
              disabled={submitting}
              autoComplete="username"
            />
          </div>
          <div className="flex flex-col gap-1.5">
            <Label htmlFor={`${formId}-password`}>Password</Label>
            <Input
              id={`${formId}-password`}
              type="password"
              required
              value={form.imapPassword}
              onChange={(event) => setForm((prev) => ({ ...prev, imapPassword: event.target.value }))}
              disabled={submitting}
              autoComplete="current-password"
            />
          </div>
          <Button type="submit" disabled={submitting} className="mt-2">
            {submitting ? 'Signing in…' : 'Sign in'}
          </Button>
        </form>
      </div>
    </div>
  )
}
