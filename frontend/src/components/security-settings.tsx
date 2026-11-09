import { useCallback, useEffect, useId, useRef, useState, type FormEvent, type ReactNode } from 'react'
import QRCode from 'qrcode'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Notice } from '@/components/ui/notice'
import { VerifyDialog, type VerifiedStep } from '@/components/verify-dialog'
import { useNotify } from '@/context/notify-context'
import { useSession } from '@/hooks/use-session'
import {
  ApiError,
  changePassword,
  disableTwoFactor,
  enrollTwoFactor,
  getPasswordStatus,
  getRecoveryAddress,
  regenerateRecoveryCodes,
  setRecoveryAddress,
  verifyTwoFactor,
  type PasswordStatus,
} from '@/lib/api'
import { formatMessageDate } from '@/lib/format-date'
import { useClock } from '@/hooks/use-clock'

interface RowProps {
  title: string
  detail?: ReactNode
  children: ReactNode
}

function Row({ title, detail, children }: RowProps) {
  return (
    <li className="flex flex-col gap-3 p-4 sm:flex-row sm:items-center sm:justify-between">
      <div className="flex min-w-0 flex-col gap-0.5">
        <span className="text-sm font-medium">{title}</span>
        {detail && <span className="text-xs break-words text-muted-foreground">{detail}</span>}
      </div>
      <div className="flex shrink-0 flex-wrap gap-2">{children}</div>
    </li>
  )
}

/** A step's failures that mean "verify again" rather than "fix this field". */
function needsReverifying(err: unknown, step: VerifiedStep): boolean {
  if (!(err instanceof ApiError)) return false
  if (err.code === 'verification_required') {
    step.reverify('That took too long. Please verify again.')
    return true
  }
  if (err.code === 'password_needed') {
    step.reverify('Enter your current password to change it.', 'password')
    return true
  }
  return false
}

/** Settings → Security: one row per setting, each opening the verification modal. */
export function SecuritySettings() {
  return (
    <div className="flex flex-col gap-4">
      <h2 className="text-lg font-semibold">Security</h2>
      <ul className="flex max-w-2xl flex-col divide-y rounded-lg border">
        <PasswordRow />
        <RecoveryAddressRow />
        <TwoFactorRow />
      </ul>
    </div>
  )
}

function PasswordRow() {
  const [status, setStatus] = useState<PasswordStatus | 'unknown' | null>(null)
  const [open, setOpen] = useState(false)
  const clock = useClock()
  const supported = status === null || status === 'unknown' ? status : status.supported

  const load = useCallback(() => {
    getPasswordStatus()
      .then(setStatus)
      .catch((err: unknown) => {
        console.warn('Could not find out whether passwords can be changed', err)
        setStatus('unknown')
      })
  }, [])

  useEffect(load, [load])

  const detail =
    supported === false
      ? "This mailbox's mail server can't change passwords here."
      : supported === 'unknown'
        ? 'Not available right now.'
        : status === null || status === 'unknown'
          ? undefined
          : `Last changed: ${status.changedAt === null ? 'Never' : formatMessageDate(status.changedAt, undefined, undefined, clock)}`

  return (
    <Row title="Password" detail={detail}>
      <Button type="button" variant="outline" size="sm" disabled={supported !== true} onClick={() => setOpen(true)}>
        Change
      </Button>
      <VerifyDialog open={open} onOpenChange={setOpen} action="change_password" title="Change password">
        {(step) => <NewPasswordStep step={step} onChanged={load} />}
      </VerifyDialog>
    </Row>
  )
}

function NewPasswordStep({ step, onChanged }: { step: VerifiedStep; onChanged: () => void }) {
  const [next, setNext] = useState('')
  const [repeat, setRepeat] = useState('')
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const id = useId()
  const notify = useNotify()

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const startedAt = Date.now()
    if (next !== repeat) {
      setError("Passwords don't match.")
      return
    }
    setError(null)
    setBusy(true)
    try {
      await changePassword(step.grant, next)
      notify({ tone: 'success', text: 'Password changed', startedAt })
      onChanged()
      step.close()
    } catch (err) {
      if (needsReverifying(err, step)) return
      if (err instanceof ApiError && err.code === 'password_rejected') setError(err.message)
      else setError(err instanceof ApiError && err.message ? err.message : 'Could not change the password.')
    } finally {
      setBusy(false)
    }
  }

  return (
    <form className="flex flex-col gap-3" onSubmit={(event) => void handleSubmit(event)}>
      <div className="flex flex-col gap-1.5">
        <Label htmlFor={`${id}-next`}>New password</Label>
        <Input
          id={`${id}-next`}
          type="password"
          autoComplete="new-password"
          autoFocus
          required
          value={next}
          aria-invalid={error !== null}
          aria-describedby={error !== null ? `${id}-error` : undefined}
          onChange={(event) => setNext(event.target.value)}
        />
        {error !== null && (
          <p id={`${id}-error`} role="alert" className="text-sm text-destructive">
            {error}
          </p>
        )}
      </div>
      <div className="flex flex-col gap-1.5">
        <Label htmlFor={`${id}-repeat`}>Repeat new password</Label>
        <Input
          id={`${id}-repeat`}
          type="password"
          autoComplete="new-password"
          required
          value={repeat}
          onChange={(event) => setRepeat(event.target.value)}
        />
      </div>
      <Button type="submit" disabled={busy} className="w-full">
        Change password
      </Button>
    </form>
  )
}

function RecoveryAddressRow() {
  const [current, setCurrent] = useState<{ address: string | null; pending: string | null } | null>(null)
  const [reason, setReason] = useState<string | null>(null)
  const [open, setOpen] = useState(false)

  const load = useCallback(() => {
    getRecoveryAddress()
      .then(setCurrent)
      .catch((err: unknown) => {
        if (err instanceof ApiError && err.code === 'unsupported') {
          setReason("Needs outgoing mail, which isn't set up on this server.")
        } else {
          console.warn('Could not load the recovery address', err)
          setReason('Not available right now.')
        }
      })
  }, [])

  useEffect(load, [load])

  const detail =
    reason ??
    (current === null
      ? ' '
      : `${current.address ?? 'None'}${current.pending !== null ? ` · Waiting for confirmation: ${current.pending}` : ''}`)

  return (
    <Row title="Recovery address" detail={detail}>
      <Button type="button" variant="outline" size="sm" disabled={reason !== null || current === null} onClick={() => setOpen(true)}>
        {current?.address ? 'Change' : 'Add'}
      </Button>
      <VerifyDialog
        open={open}
        onOpenChange={setOpen}
        action="change_recovery"
        title={current?.address ? 'Change recovery address' : 'Add recovery address'}
      >
        {(step) => <NewRecoveryStep step={step} onSaved={load} />}
      </VerifyDialog>
    </Row>
  )
}

function NewRecoveryStep({ step, onSaved }: { step: VerifiedStep; onSaved: () => void }) {
  const [address, setAddress] = useState('')
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const id = useId()
  const notify = useNotify()

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const startedAt = Date.now()
    setError(null)
    setBusy(true)
    try {
      await setRecoveryAddress(step.grant, address.trim())
      notify({ tone: 'success', text: 'Confirmation link sent.', startedAt })
      onSaved()
      step.close()
    } catch (err) {
      if (needsReverifying(err, step)) return
      setError(err instanceof ApiError && err.message ? err.message : 'Could not save the recovery address.')
    } finally {
      setBusy(false)
    }
  }

  return (
    <form className="flex flex-col gap-3" onSubmit={(event) => void handleSubmit(event)}>
      <div className="flex flex-col gap-1.5">
        <Label htmlFor={`${id}-address`}>Recovery address</Label>
        <Input
          id={`${id}-address`}
          type="email"
          autoComplete="email"
          autoFocus
          required
          value={address}
          aria-invalid={error !== null}
          aria-describedby={error !== null ? `${id}-error` : undefined}
          onChange={(event) => setAddress(event.target.value)}
        />
        {error !== null && (
          <p id={`${id}-error`} role="alert" className="text-sm text-destructive">
            {error}
          </p>
        )}
      </div>
      <Button type="submit" disabled={busy} className="w-full">
        Send confirmation link
      </Button>
    </form>
  )
}

function TwoFactorRow() {
  const { session, setTwoFactorEnabled } = useSession()
  const enabled = session.status === 'authenticated' && session.twoFactorEnabled
  const [dialog, setDialog] = useState<'on' | 'off' | 'codes' | null>(null)
  const close = (open: boolean) => {
    if (!open) setDialog(null)
  }

  return (
    <Row title="Two-factor authentication" detail={enabled ? 'On' : 'Off'}>
      {enabled ? (
        <>
          <Button type="button" variant="outline" size="sm" onClick={() => setDialog('codes')}>
            New recovery codes
          </Button>
          <Button type="button" variant="outline" size="sm" onClick={() => setDialog('off')}>
            Turn off
          </Button>
        </>
      ) : (
        <Button type="button" variant="outline" size="sm" onClick={() => setDialog('on')}>
          Turn on
        </Button>
      )}
      <VerifyDialog open={dialog === 'on'} onOpenChange={close} action="two_factor_on" title="Turn on two-factor authentication">
        {(step) => <EnrollStep step={step} onEnabled={() => setTwoFactorEnabled(true)} />}
      </VerifyDialog>
      <VerifyDialog open={dialog === 'off'} onOpenChange={close} action="two_factor_manage" title="Turn off two-factor authentication">
        {(step) => <TurnOffStep step={step} onDisabled={() => setTwoFactorEnabled(false)} />}
      </VerifyDialog>
      <VerifyDialog open={dialog === 'codes'} onOpenChange={close} action="two_factor_manage" title="New recovery codes">
        {(step) => <NewCodesStep step={step} />}
      </VerifyDialog>
    </Row>
  )
}

/** Runs `run` once; a grant works once, and React may start an effect twice in development. */
function useOnce(run: () => void) {
  const first = useRef<(() => void) | null>(run)
  useEffect(() => {
    const pending = first.current
    first.current = null
    pending?.()
  }, [])
}

function RecoveryCodes({ codes, onDone }: { codes: string[]; onDone: () => void }) {
  return (
    <div className="flex flex-col gap-3">
      <p className="text-sm text-muted-foreground">Save these now. They won't be shown again.</p>
      <ul className="grid grid-cols-2 gap-1 rounded-lg border p-3 font-mono text-sm select-all">
        {codes.map((code) => (
          <li key={code}>{code}</li>
        ))}
      </ul>
      <Button type="button" className="w-full" onClick={onDone}>
        Done
      </Button>
    </div>
  )
}

function EnrollStep({ step, onEnabled }: { step: VerifiedStep; onEnabled: () => void }) {
  const [uri, setUri] = useState<string | null>(null)
  const [qr, setQr] = useState<string | null>(null)
  const [code, setCode] = useState('')
  const [codes, setCodes] = useState<string[] | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const id = useId()

  useOnce(() => {
    enrollTwoFactor(step.grant)
      .then(({ provisioningUri }) => {
        setUri(provisioningUri)
        return QRCode.toDataURL(provisioningUri).then(setQr)
      })
      .catch((err: unknown) => {
        if (!needsReverifying(err, step)) setError('Could not start. Please try again.')
      })
  })

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setError(null)
    setBusy(true)
    try {
      const { recoveryCodes } = await verifyTwoFactor(code.trim())
      setCodes(recoveryCodes)
      onEnabled()
    } catch (err) {
      setError(err instanceof ApiError && err.code === 'invalid_code' ? "That code wasn't accepted." : 'Could not verify that code.')
    } finally {
      setBusy(false)
    }
  }

  if (codes !== null) return <RecoveryCodes codes={codes} onDone={step.close} />
  if (uri === null) return error !== null ? <Notice tone="danger">{error}</Notice> : <p className="text-sm text-muted-foreground">Starting…</p>

  return (
    <form className="flex flex-col gap-3" onSubmit={(event) => void handleSubmit(event)}>
      <p className="text-sm text-muted-foreground">Scan with your authenticator app.</p>
      {qr !== null && <img src={qr} alt="Authenticator setup QR code" className="mx-auto size-44" />}
      <div className="flex flex-col gap-1.5">
        <Label htmlFor={`${id}-key`}>Setup key</Label>
        <Input id={`${id}-key`} readOnly value={new URL(uri).searchParams.get('secret') ?? uri} onFocus={(event) => event.target.select()} />
      </div>
      <div className="flex flex-col gap-1.5">
        <Label htmlFor={`${id}-code`}>Code from the app</Label>
        <Input
          id={`${id}-code`}
          inputMode="numeric"
          autoComplete="one-time-code"
          autoFocus
          required
          value={code}
          aria-invalid={error !== null}
          aria-describedby={error !== null ? `${id}-error` : undefined}
          onChange={(event) => setCode(event.target.value)}
        />
        {error !== null && (
          <p id={`${id}-error`} role="alert" className="text-sm text-destructive">
            {error}
          </p>
        )}
      </div>
      <Button type="submit" disabled={busy} className="w-full">
        Turn on
      </Button>
    </form>
  )
}

function TurnOffStep({ step, onDisabled }: { step: VerifiedStep; onDisabled: () => void }) {
  const [error, setError] = useState<string | null>(null)
  const notify = useNotify()

  useOnce(() => {
    const startedAt = Date.now()
    disableTwoFactor(step.grant)
      .then(() => {
        onDisabled()
        notify({ tone: 'success', text: 'Two-factor authentication is off', startedAt })
        step.close()
      })
      .catch((err: unknown) => {
        if (!needsReverifying(err, step)) setError('Could not turn it off. Please try again.')
      })
  })

  return error !== null ? <Notice tone="danger">{error}</Notice> : <p className="text-sm text-muted-foreground">Turning off…</p>
}

function NewCodesStep({ step }: { step: VerifiedStep }) {
  const [codes, setCodes] = useState<string[] | null>(null)
  const [error, setError] = useState<string | null>(null)

  useOnce(() => {
    regenerateRecoveryCodes(step.grant)
      .then(({ recoveryCodes }) => setCodes(recoveryCodes))
      .catch((err: unknown) => {
        if (!needsReverifying(err, step)) setError('Could not make new codes. Please try again.')
      })
  })

  if (codes !== null) return <RecoveryCodes codes={codes} onDone={step.close} />
  return error !== null ? <Notice tone="danger">{error}</Notice> : <p className="text-sm text-muted-foreground">Making new codes…</p>
}
