/**
 * `TwoFactorSettings` is a small trigger (mailbox header placement, alongside
 * `AccountSwitcher`/`FiltersButton`) that owns a `Sheet` for managing the caller's
 * own two-factor authentication (FR-016–FR-018), mirroring `filters-button.tsx`'s
 * trigger-owns-panel-state pattern.
 *
 * State machine mirrors data-model.md's `TwoFactorEnrollmentState`:
 * - `inactive` (session's `twoFactorEnabled` is `false`): offers "Enable two-factor
 *   authentication".
 * - `enrolling` (purely client-side/transient, entered after `enrollTwoFactor`):
 *   renders the `provisioningUri` as a QR code (via the `qrcode` package,
 *   research.md §4 — never sent to any third-party service) plus a selectable text
 *   fallback, and a verify-code form. A wrong code (`ApiError` with
 *   `code: 'invalid_code'`) shows an error and stays in `enrolling` — it does not
 *   activate. Navigating away without verifying simply drops this local state
 *   (spec.md's Edge Cases: "an abandoned enrollment must not lock the person out") —
 *   nothing enrolling-related is ever persisted server-side from the frontend's view.
 * - `active` (session's `twoFactorEnabled` is `true`): offers "Disable" and
 *   "Regenerate recovery codes".
 *
 * Recovery codes returned by a successful `verifyTwoFactor`/`regenerateRecoveryCodes`
 * call are held only in this component's local state, shown exactly once (SC-009),
 * and are never logged to the console, written to `localStorage`/`sessionStorage`, or
 * refetchable after leaving this screen — closing the sheet clears them, and there is
 * no code path that requests them again.
 */
import { useEffect, useId, useState, type FormEvent } from 'react'
import QRCode from 'qrcode'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet'
import { useSession } from '@/hooks/use-session'
import {
  ApiError,
  disableTwoFactor,
  enrollTwoFactor,
  regenerateRecoveryCodes,
  verifyTwoFactor,
} from '@/lib/api'

type EnrollmentStatus = 'inactive' | 'enrolling' | 'active'

export function TwoFactorSettings() {
  const { session, setTwoFactorEnabled } = useSession()
  const isEnabled = session.status === 'authenticated' && session.twoFactorEnabled

  const [open, setOpen] = useState(false)
  const [status, setStatus] = useState<EnrollmentStatus>(isEnabled ? 'active' : 'inactive')
  const [provisioningUri, setProvisioningUri] = useState<string | null>(null)
  const [qrDataUrl, setQrDataUrl] = useState<string | null>(null)
  const [code, setCode] = useState('')
  const [recoveryCodes, setRecoveryCodes] = useState<string[] | null>(null)
  const [busy, setBusy] = useState(false)
  const [errorMessage, setErrorMessage] = useState<string | null>(null)
  const formId = useId()

  // Keep this screen's local status in sync with the session's current
  // twoFactorEnabled flag whenever the sheet is (re)opened, without disturbing an
  // in-progress `enrolling` step.
  useEffect(() => {
    if (open && status !== 'enrolling') {
      setStatus(isEnabled ? 'active' : 'inactive')
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open])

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
    setRecoveryCodes(null)
    setErrorMessage(null)
  }

  function handleOpenChange(nextOpen: boolean) {
    if (!nextOpen) {
      // Closing the sheet drops any not-yet-verified enrollment and, per SC-009,
      // discards any displayed recovery codes for good — they are never re-shown.
      resetTransientState()
      setStatus(isEnabled ? 'active' : 'inactive')
    }
    setOpen(nextOpen)
  }

  async function handleStartEnroll() {
    setErrorMessage(null)
    setBusy(true)
    try {
      const { provisioningUri: uri } = await enrollTwoFactor()
      setProvisioningUri(uri)
      setStatus('enrolling')
    } catch (err) {
      setErrorMessage(
        err instanceof ApiError ? err.message : 'Could not start two-factor enrollment. Please try again.',
      )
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
    setErrorMessage(null)
    setBusy(true)
    try {
      await disableTwoFactor()
      setTwoFactorEnabled(false)
      setStatus('inactive')
      resetTransientState()
    } catch (err) {
      setErrorMessage(err instanceof ApiError ? err.message : 'Could not disable two-factor authentication.')
    } finally {
      setBusy(false)
    }
  }

  async function handleRegenerate() {
    setErrorMessage(null)
    setBusy(true)
    try {
      const { recoveryCodes: codes } = await regenerateRecoveryCodes()
      setRecoveryCodes(codes)
    } catch (err) {
      setErrorMessage(err instanceof ApiError ? err.message : 'Could not regenerate recovery codes.')
    } finally {
      setBusy(false)
    }
  }

  return (
    <>
      <Button type="button" variant="outline" onClick={() => setOpen(true)}>
        Security
      </Button>
      <Sheet open={open} onOpenChange={handleOpenChange}>
        <SheetContent side="right" className="w-full sm:max-w-md">
          <SheetHeader>
            <SheetTitle>Two-factor authentication</SheetTitle>
            <SheetDescription>
              Add a second step to your login using an authenticator app.
            </SheetDescription>
          </SheetHeader>

          <div className="flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto px-4 pb-4">
            {errorMessage && (
              <div role="alert" className="rounded-lg bg-destructive/10 p-3 text-sm text-destructive">
                {errorMessage}
              </div>
            )}

            {status === 'inactive' && (
              <div className="flex flex-col gap-3">
                <p className="text-sm text-muted-foreground">
                  Two-factor authentication is currently off.
                </p>
                <Button type="button" onClick={handleStartEnroll} disabled={busy}>
                  {busy ? 'Starting…' : 'Enable two-factor authentication'}
                </Button>
              </div>
            )}

            {status === 'enrolling' && provisioningUri && (
              <div className="flex flex-col gap-4">
                <p className="text-sm text-muted-foreground">
                  Scan this code with your authenticator app, or enter the setup key manually.
                </p>
                {qrDataUrl && (
                  <img
                    src={qrDataUrl}
                    alt="Scannable authenticator setup QR code"
                    className="mx-auto h-48 w-48"
                  />
                )}
                <div className="flex flex-col gap-1.5">
                  <Label htmlFor={`${formId}-setup-key`}>Setup key (manual entry)</Label>
                  <Input id={`${formId}-setup-key`} readOnly value={provisioningUri} onFocus={(event) => event.target.select()} />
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
                  <Button type="submit" disabled={busy}>
                    {busy ? 'Verifying…' : 'Verify and enable'}
                  </Button>
                </form>
              </div>
            )}

            {status === 'active' && (
              <div className="flex flex-col gap-3">
                <p className="text-sm text-muted-foreground">Two-factor authentication is on.</p>
                <Button type="button" variant="outline" onClick={handleRegenerate} disabled={busy}>
                  {busy ? 'Regenerating…' : 'Regenerate recovery codes'}
                </Button>
                <Button type="button" variant="destructive" onClick={handleDisable} disabled={busy}>
                  {busy ? 'Disabling…' : 'Disable two-factor authentication'}
                </Button>
              </div>
            )}

            {recoveryCodes && (
              <div className="flex flex-col gap-2 rounded-lg border p-3">
                <p className="text-sm font-medium">Save your recovery codes</p>
                <p className="text-sm text-muted-foreground">
                  Each code can be used once if you lose access to your authenticator app. These
                  codes are shown only this once — store them somewhere safe now.
                </p>
                <ul className="grid grid-cols-2 gap-1 font-mono text-sm select-all">
                  {recoveryCodes.map((recoveryCode) => (
                    <li key={recoveryCode}>{recoveryCode}</li>
                  ))}
                </ul>
              </div>
            )}
          </div>
        </SheetContent>
      </Sheet>
    </>
  )
}
