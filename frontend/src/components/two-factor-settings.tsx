/**
 * `TwoFactorSettings` is the Security section of `/settings` (`settings-view.tsx`) —
 * no longer a rail-icon-triggered `Sheet` (moved off the rail per the account-menu
 * overhaul; see `app-sidebar.tsx`/`nav-user.tsx`). It manages the caller's own
 * two-factor authentication (FR-016–FR-018) and is always "open": there is no
 * trigger/panel state to own now, just the state machine below rendered inline.
 *
 * State machine mirrors data-model.md's `TwoFactorEnrollmentState`:
 * - `inactive` (session's `twoFactorEnabled` is `false`): offers "Enable two-factor
 *   authentication", which needs the mail password.
 * - `enrolling` (purely client-side/transient, entered after `enrollTwoFactor`):
 *   renders the `provisioningUri` as a QR code (via the `qrcode` package,
 *   research.md §4 — never sent to any third-party service) plus a selectable text
 *   fallback, and a verify-code form. A wrong code (`ApiError` with
 *   `code: 'invalid_code'`) shows an error and stays in `enrolling` — it does not
 *   activate. Navigating away without verifying simply drops this local state
 *   (spec.md's Edge Cases: "an abandoned enrollment must not lock the person out") —
 *   nothing enrolling-related is ever persisted server-side from the frontend's view.
 * - `active` (session's `twoFactorEnabled` is `true`): offers "Disable" and
 *   "Regenerate recovery codes", which need a current code.
 *
 * Recovery codes returned by a successful `verifyTwoFactor`/`regenerateRecoveryCodes`
 * call are held only in this component's local state, shown exactly once (SC-009),
 * and are never logged to the console, written to `localStorage`/`sessionStorage`, or
 * refetchable after leaving this screen. Since there's no "close" affordance anymore,
 * the codes stay visible until superseded by a fresh `handleVerify`/`handleRegenerate`
 * call or the component unmounts (navigating away from `/settings`) — the guarantee
 * is "never refetchable," not "hidden after N seconds."
 *
 * Failures to start enrolment, disable or regenerate go to the bottom message (spec
 * 014); a rejected password or code stays here, next to its field.
 */
import { useEffect, useId, useState, type FormEvent } from 'react'
import QRCode from 'qrcode'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { useNotify } from '@/context/notify-context'
import { useSession } from '@/hooks/use-session'
import {
  ApiError,
  disableTwoFactor,
  enrollTwoFactor,
  regenerateRecoveryCodes,
  verifyTwoFactor,
} from '@/lib/api'

type EnrollmentStatus = 'inactive' | 'enrolling' | 'active'

function serverMessage(err: unknown, fallback: string): string {
  return err instanceof ApiError && err.message ? err.message : fallback
}

/** The inline message for a rejected password or code, or null for any other failure. */
function proofMessage(err: unknown): string | null {
  if (!(err instanceof ApiError)) return null
  switch (err.code) {
    case 'invalid_password':
      return 'Wrong password.'
    case 'invalid_code':
      return "That code wasn't accepted. Please try again."
    case 'too_many_attempts':
      return 'Too many attempts. Please wait and try again.'
    default:
      return null
  }
}

export function TwoFactorSettings() {
  const { session, setTwoFactorEnabled } = useSession()
  const isEnabled = session.status === 'authenticated' && session.twoFactorEnabled

  const [status, setStatus] = useState<EnrollmentStatus>(isEnabled ? 'active' : 'inactive')
  const [provisioningUri, setProvisioningUri] = useState<string | null>(null)
  const [qrDataUrl, setQrDataUrl] = useState<string | null>(null)
  const [code, setCode] = useState('')
  const [password, setPassword] = useState('')
  const [proofCode, setProofCode] = useState('')
  const [recoveryCodes, setRecoveryCodes] = useState<string[] | null>(null)
  const [busy, setBusy] = useState(false)
  const [errorMessage, setErrorMessage] = useState<string | null>(null)
  const formId = useId()
  const notify = useNotify()

  useEffect(() => {
    if (!provisioningUri) {
      setQrDataUrl(null)
      return
    }
    let cancelled = false
    QRCode.toDataURL(provisioningUri)
      .then((dataUrl) => {
        if (!cancelled) setQrDataUrl(dataUrl)
      })
      .catch(() => {
        if (!cancelled) setQrDataUrl(null)
      })
    return () => {
      cancelled = true
    }
  }, [provisioningUri])

  function resetTransientState() {
    setProvisioningUri(null)
    setQrDataUrl(null)
    setCode('')
    setPassword('')
    setProofCode('')
    setRecoveryCodes(null)
    setErrorMessage(null)
  }

  async function handleStartEnroll(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const startedAt = Date.now()
    setErrorMessage(null)
    setBusy(true)
    try {
      const { provisioningUri: uri } = await enrollTwoFactor(password)
      setPassword('')
      setProvisioningUri(uri)
      setStatus('enrolling')
    } catch (err) {
      const message = proofMessage(err)
      if (message !== null) setErrorMessage(message)
      else notify({ tone: 'danger', text: serverMessage(err, 'Could not start two-factor enrollment'), startedAt })
    } finally {
      setBusy(false)
    }
  }

  async function handleVerify(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setErrorMessage(null)
    setBusy(true)
    try {
      const { recoveryCodes: codes } = await verifyTwoFactor(code.trim())
      setRecoveryCodes(codes)
      setStatus('active')
      setTwoFactorEnabled(true)
      setCode('')
    } catch (err) {
      // Stays in `enrolling` — a wrong code must not activate 2FA.
      setErrorMessage(
        err instanceof ApiError && err.code === 'invalid_code'
          ? "That code wasn't accepted. Please try again."
          : 'Could not verify that code. Please try again.',
      )
    } finally {
      setBusy(false)
    }
  }

  async function handleDisable() {
    const startedAt = Date.now()
    setErrorMessage(null)
    setBusy(true)
    try {
      await disableTwoFactor(proofCode.trim())
      setTwoFactorEnabled(false)
      setStatus('inactive')
      resetTransientState()
    } catch (err) {
      const message = proofMessage(err)
      if (message !== null) setErrorMessage(message)
      else notify({ tone: 'danger', text: serverMessage(err, 'Could not disable two-factor authentication'), startedAt })
    } finally {
      setBusy(false)
    }
  }

  async function handleRegenerate() {
    const startedAt = Date.now()
    setErrorMessage(null)
    setBusy(true)
    try {
      const { recoveryCodes: codes } = await regenerateRecoveryCodes(proofCode.trim())
      setRecoveryCodes(codes)
      setProofCode('')
    } catch (err) {
      const message = proofMessage(err)
      if (message !== null) setErrorMessage(message)
      else notify({ tone: 'danger', text: serverMessage(err, 'Could not regenerate recovery codes'), startedAt })
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="flex flex-col gap-4">
      <h2 className="text-lg font-semibold">Security</h2>
      <header className="flex flex-col gap-0.5">
        <h3 className="text-sm font-semibold">Two-factor authentication</h3>
        <p className="text-xs text-muted-foreground">A second step when you sign in, from an authenticator app.</p>
      </header>

      {errorMessage && (
        <div role="alert" className="rounded-lg bg-destructive/10 p-3 text-sm text-destructive">
          {errorMessage}
        </div>
      )}

      {status === 'inactive' && (
        <form className="flex max-w-sm flex-col gap-3" onSubmit={handleStartEnroll}>
          <div className="flex flex-col gap-1.5">
            <Label htmlFor={`${formId}-password`}>Password</Label>
            <Input
              id={`${formId}-password`}
              type="password"
              required
              value={password}
              onChange={(event) => setPassword(event.target.value)}
              disabled={busy}
              autoComplete="current-password"
            />
          </div>
          <Button type="submit" disabled={busy} className="self-start">
            {busy ? 'Starting…' : 'Enable two-factor authentication'}
          </Button>
        </form>
      )}

      {status === 'enrolling' && provisioningUri && (
        <div className="flex max-w-sm flex-col gap-4">
          <p className="text-sm text-muted-foreground">
            Scan this code with your authenticator app, or enter the setup key manually.
          </p>
          {qrDataUrl && (
            <img src={qrDataUrl} alt="Scannable authenticator setup QR code" className="mx-auto h-48 w-48" />
          )}
          <div className="flex flex-col gap-1.5">
            <Label htmlFor={`${formId}-setup-key`}>Setup key (manual entry)</Label>
            <Input
              id={`${formId}-setup-key`}
              readOnly
              value={provisioningUri}
              onFocus={(event) => event.target.select()}
            />
          </div>

          <form id={formId} className="flex flex-col gap-3" onSubmit={handleVerify}>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor={`${formId}-code`}>Verification code</Label>
              <Input
                id={`${formId}-code`}
                required
                autoFocus
                value={code}
                onChange={(event) => setCode(event.target.value)}
                disabled={busy}
                autoComplete="one-time-code"
              />
            </div>
            <Button type="submit" disabled={busy} className="self-start">
              {busy ? 'Verifying…' : 'Verify and enable'}
            </Button>
          </form>
        </div>
      )}

      {status === 'active' && (
        <div className="flex flex-col gap-3">
          <p className="text-sm text-muted-foreground">Two-factor authentication is on.</p>
          <div className="flex max-w-sm flex-col gap-1.5">
            <Label htmlFor={`${formId}-proof-code`}>Authenticator or recovery code</Label>
            <Input
              id={`${formId}-proof-code`}
              value={proofCode}
              onChange={(event) => setProofCode(event.target.value)}
              disabled={busy}
              autoComplete="one-time-code"
            />
          </div>
          <div className="flex flex-wrap gap-2">
            <Button type="button" variant="outline" onClick={handleRegenerate} disabled={busy || proofCode.trim() === ''}>
              {busy ? 'Regenerating…' : 'Regenerate recovery codes'}
            </Button>
            <Button type="button" variant="destructive" onClick={handleDisable} disabled={busy || proofCode.trim() === ''}>
              {busy ? 'Disabling…' : 'Disable two-factor authentication'}
            </Button>
          </div>
        </div>
      )}

      {recoveryCodes && (
        <div className="flex max-w-sm flex-col gap-2 rounded-lg border p-3">
          <p className="text-sm font-medium">Save your recovery codes</p>
          <p className="text-sm text-muted-foreground">
            Each code can be used once if you lose access to your authenticator app. These codes
            are shown only this once — store them somewhere safe now.
          </p>
          <ul className="grid grid-cols-2 gap-1 font-mono text-sm select-all">
            {recoveryCodes.map((recoveryCode) => (
              <li key={recoveryCode}>{recoveryCode}</li>
            ))}
          </ul>
        </div>
      )}
    </div>
  )
}
