/**
 * `LoginForm` collects mailbox connection details (host, port, TLS mode, username,
 * password — FR-001) and calls `login`. The backend's `Service.Login` does a live
 * IMAP connection using exactly what's submitted here (contracts/auth-api.md) — there
 * is no server-side default or autodiscovery — so host/port/security stay real,
 * required fields; they're just tucked behind a closed-by-default "Advanced" disclosure
 * (`advancedOpen`) since most people never need to see or think about them day to day.
 * "Username" is labeled "Email address" since that's what it is for the overwhelming
 * majority of IMAP providers, without renaming the underlying `imapUsername` field the
 * backend contract expects or hard-requiring email *format*: some real IMAP servers
 * (e.g. this project's own Greenmail dev/test setup, see quickstart.md) authenticate
 * with a bare, non-email username, so the input stays `type="text"` rather than
 * `type="email"` — the latter would make the browser silently refuse to submit a
 * legitimate non-email login.
 *
 * On `two_factor_required`, transitions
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
import { ChevronDownIcon } from 'lucide-react'
import { AuthShell } from '@/components/auth-shell'
import { AuthStatusLed } from '@/components/auth-status-led'
import { Button } from '@/components/ui/button'
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from '@/components/ui/collapsible'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { useSession } from '@/hooks/use-session'
import { ApiError, getSession, login, setAccessToken } from '@/lib/api'
import type { LoginRequest } from '@/lib/api-types'

const nameplateLabel = 'text-[0.6875rem] font-semibold tracking-[0.1em] text-muted-foreground uppercase'

const TLS_MODE_LABELS: Record<LoginRequest['imapTlsMode'], string> = {
  tls: 'TLS',
  starttls: 'STARTTLS',
  none: 'None',
}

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
  const [advancedOpen, setAdvancedOpen] = useState(false)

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
    <AuthShell title="Sign in">
      {errorMessage && (
        <div role="alert" className="mb-4 rounded-lg bg-destructive/10 p-3 text-sm text-destructive">
          {errorMessage}
        </div>
      )}

      <form id={formId} className="flex flex-col gap-3" onSubmit={handleSubmit}>
        <div className="flex flex-col gap-1.5">
          <Label htmlFor={`${formId}-username`} className={nameplateLabel}>
            Email address
          </Label>
          <Input
            id={`${formId}-username`}
            required
            value={form.imapUsername}
            onChange={(event) => setForm((prev) => ({ ...prev, imapUsername: event.target.value }))}
            disabled={submitting}
            autoComplete="email"
            inputMode="email"
          />
        </div>
        <div className="flex flex-col gap-1.5">
          <Label htmlFor={`${formId}-password`} className={nameplateLabel}>
            Password
          </Label>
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

        <Collapsible open={advancedOpen} onOpenChange={setAdvancedOpen}>
          <CollapsibleTrigger
            type="button"
            className="flex items-center gap-1 text-[0.6875rem] font-semibold tracking-widest text-muted-foreground uppercase hover:text-foreground"
          >
            <ChevronDownIcon className="size-3 transition-transform data-open:rotate-180" />
            Advanced
          </CollapsibleTrigger>
          <CollapsibleContent className="flex flex-col gap-3 pt-3">
            <div className="flex flex-col gap-1.5">
              <Label htmlFor={`${formId}-host`} className={nameplateLabel}>
                Mail server host
              </Label>
              <Input
                id={`${formId}-host`}
                className="font-mono"
                value={form.imapHost}
                onChange={(event) => setForm((prev) => ({ ...prev, imapHost: event.target.value }))}
                disabled={submitting}
                autoComplete="off"
              />
            </div>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor={`${formId}-port`} className={nameplateLabel}>
                Port
              </Label>
              <Input
                id={`${formId}-port`}
                type="number"
                className="font-mono tabular-nums"
                value={form.imapPort}
                onChange={(event) => setForm((prev) => ({ ...prev, imapPort: event.target.value }))}
                disabled={submitting}
              />
            </div>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor={`${formId}-tls-mode`} className={nameplateLabel}>
                Security
              </Label>
              <Select
                value={form.imapTlsMode}
                onValueChange={(value) =>
                  setForm((prev) => ({
                    ...prev,
                    imapTlsMode: value as LoginRequest['imapTlsMode'],
                  }))
                }
                disabled={submitting}
              >
                <SelectTrigger id={`${formId}-tls-mode`} className="w-full">
                  <SelectValue>
                    {(value: LoginRequest['imapTlsMode']) => TLS_MODE_LABELS[value]}
                  </SelectValue>
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="tls">TLS</SelectItem>
                  <SelectItem value="starttls">STARTTLS</SelectItem>
                  <SelectItem value="none">None</SelectItem>
                </SelectContent>
              </Select>
            </div>
          </CollapsibleContent>
        </Collapsible>

        <div className="mt-2 flex items-center gap-3">
          <AuthStatusLed status={submitting ? 'busy' : errorMessage ? 'error' : 'idle'} />
          <Button type="submit" disabled={submitting} className="flex-1">
            {submitting ? 'Signing in…' : 'Sign in'}
          </Button>
        </div>
      </form>
    </AuthShell>
  )
}
