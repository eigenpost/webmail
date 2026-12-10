import { useCallback, useEffect, useId, useRef, useState, type FormEvent, type ReactNode } from 'react'
import QRCode from 'qrcode'
import { Button } from '@eigenpost/ui/components/button'
import { Input } from '@eigenpost/ui/components/input'
import { Label } from '@eigenpost/ui/components/label'
import { Notice } from '@eigenpost/ui/components/notice'
import { VerifyDialog, type VerifiedStep } from '@/components/verify-dialog'
import { SessionsSection } from '@/components/sessions-section'
import { AppPasswordsSection } from '@/components/app-passwords'
import { SecondFactorsSection, type RecoveryAddressState } from '@/components/second-factors'
import { needsReverifying } from '@/lib/reverify'
import { useNotify } from '@eigenpost/ui/lib/notify'
import { useAccounts } from '@/hooks/use-accounts'
import { useSession } from '@/hooks/use-session'
import {
  ApiError,
  changePassword,
  disableTwoFactor,
  enrollTwoFactor,
  getPasswordStatus,
  getRecoveryAddress,
  listFactors,
  regenerateRecoveryCodes,
  setRecoveryAddress,
  verifyTwoFactor,
  type PasswordStatus,
} from '@/lib/api'
import type { FactorList } from '@eigenpost/api/types'
import { Skeleton } from '@eigenpost/ui/components/skeleton'
import { formatMessageDate } from '@eigenpost/i18n/format-date'
import { accountProvider } from '@/lib/provider-features'
import { useClock } from '@/hooks/use-clock'
import { t as translate, useT } from '@/i18n'
import { Unavailable, UnavailableIf } from '@eigenpost/ui/components/unavailable'
import { useOfflineReason } from '@/context/connection-context'
import { FactorUseContext } from '@/lib/factor-use'
import { RecoveryCodesView } from '@/components/factor-enroll'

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

/** The second factors as asked: kept by the bundled mail server, Eigenpost's own (a mailbox elsewhere), or not known. */
type Factors = { kind: 'server'; list: FactorList } | { kind: 'own' } | { kind: 'error' } | null

/**
 * Settings → Security: one row per setting, each opening the verification modal. A user who signs in
 * through Google or Microsoft has no Eigenpost password: the password and recovery-address rows stay,
 * disabled, saying who manages it. A mailbox on the bundled server lists its second factors in a section
 * of their own; any other keeps Eigenpost's own two-factor row.
 */
export function SecuritySettings() {
  const t = useT()
  const [status, setStatus] = useState<PasswordStatus | 'unknown' | null>(null)
  const [factors, setFactors] = useState<Factors>(null)

  const loadFactors = useCallback(() => {
    listFactors()
      .then((list) => setFactors({ kind: 'server', list }))
      .catch((err: unknown) => {
        if (err instanceof ApiError && err.code === 'not_supported') {
          setFactors({ kind: 'own' })
          return
        }
        console.warn('Could not load the second factors', err)
        setFactors({ kind: 'error' })
      })
  }, [])

  useEffect(loadFactors, [loadFactors])

  // Loaded here, not in its row: whether an email code can be added follows it.
  const [recovery, loadRecovery] = useRecoveryAddress()
  // Adding an email code can confirm a recovery address too.
  const reloadFactorsAndAddress = useCallback(() => {
    loadFactors()
    loadRecovery()
  }, [loadFactors, loadRecovery])

  const loadStatus = useCallback(() => {
    getPasswordStatus()
      .then(setStatus)
      .catch((err: unknown) => {
        console.warn('Could not find out whether passwords can be changed', err)
        setStatus('unknown')
      })
  }, [])

  useEffect(loadStatus, [loadStatus])

  const hasPassword = status === null || status === 'unknown' || status.hasPassword !== false

  return (
    <FactorUseContext value={loadFactors}>
      <div className="flex flex-col gap-4">
        <h2 className="text-lg font-semibold">{t('settings.section.security')}</h2>
        <ul className="flex max-w-2xl flex-col divide-y rounded-lg border">
          {hasPassword ? (
            <>
              <PasswordRow status={status} onChanged={loadStatus} />
              <RecoveryAddressRow recovery={recovery} onSaved={loadRecovery} />
            </>
          ) : (
            <ManagedPasswordRows />
          )}
          {factors === null && (
            <li className="p-4" role="status">
              <span className="sr-only">{t('common.loading')}</span>
              <Skeleton className="h-9 w-full" />
            </li>
          )}
          {factors?.kind === 'own' && (
            <>
              <TwoFactorRow />
              <Row title={t('settings.factors.passkeys')}>
                <UnavailableIf reason={t('settings.factors.passkeysUnavailable')}>
                  <Button type="button" variant="outline" size="sm" disabled>
                    {t('settings.factors.addPasskey')}
                  </Button>
                </UnavailableIf>
              </Row>
            </>
          )}
          {factors?.kind === 'error' && (
            <Row title={t('settings.factors.title')} detail={t('settings.security.unavailable')}>
              <Button type="button" variant="outline" size="sm" onClick={loadFactors}>
                {t('settings.shared.retry')}
              </Button>
            </Row>
          )}
        </ul>
        {factors?.kind === 'server' && <SecondFactorsSection list={factors.list} recovery={recovery} onChanged={reloadFactorsAndAddress} />}
        <AppPasswordsSection />
        <SessionsSection />
      </div>
    </FactorUseContext>
  )
}

/** The password and recovery-address rows of a user whose provider manages the password. */
function ManagedPasswordRows() {
  const t = useT()
  const { data: accounts } = useAccounts()
  const primary = accounts?.find((account) => account.isPrimary)
  const provider = primary === undefined ? null : accountProvider(primary)
  if (provider === null) return null
  const reason =
    provider === 'google' ? t('settings.security.passwordManaged.google') : t('settings.security.passwordManaged.microsoft')
  return (
    <>
      <Row title={t('settings.security.password.title')} detail={reason}>
        <Unavailable reason={reason}>
          <Button type="button" variant="outline" size="sm">
            {t('settings.security.password.change')}
          </Button>
        </Unavailable>
      </Row>
      <Row title={t('settings.security.recovery.title')} detail={reason}>
        <Unavailable reason={reason}>
          <Button type="button" variant="outline" size="sm">
            {t('settings.security.recovery.add')}
          </Button>
        </Unavailable>
      </Row>
    </>
  )
}

function PasswordRow({ status, onChanged }: { status: PasswordStatus | 'unknown' | null; onChanged: () => void }) {
  const t = useT()
  const [open, setOpen] = useState(false)
  const clock = useClock()
  const supported = status === null || status === 'unknown' ? status : status.supported

  const detail =
    supported === false
      ? t('settings.security.password.unsupported')
      : supported === 'unknown'
        ? t('settings.security.unavailable')
        : status === null || status === 'unknown'
          ? undefined
          : t('settings.security.password.lastChanged', {
              date:
                status.changedAt === null
                  ? t('settings.security.password.never')
                  : formatMessageDate(status.changedAt, undefined, undefined, clock),
            })

  return (
    <Row title={t('settings.security.password.title')} detail={detail}>
      <Button type="button" variant="outline" size="sm" disabled={supported !== true} onClick={() => setOpen(true)}>
        {t('settings.security.password.change')}
      </Button>
      <VerifyDialog open={open} onOpenChange={setOpen} action="change_password" title={t('settings.security.password.dialogTitle')}>
        {(step) => <NewPasswordStep step={step} onChanged={onChanged} />}
      </VerifyDialog>
    </Row>
  )
}

function NewPasswordStep({ step, onChanged }: { step: VerifiedStep; onChanged: () => void }) {
  const t = useT()
  const offlineReason = useOfflineReason()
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
      setError(t('settings.security.password.mismatch'))
      return
    }
    setError(null)
    setBusy(true)
    try {
      await changePassword(step.grant, next)
      notify({ tone: 'success', text: t('settings.security.password.changed'), startedAt })
      onChanged()
      step.close()
    } catch (err) {
      if (needsReverifying(err, step)) return
      if (err instanceof ApiError && err.code === 'password_rejected') setError(err.message)
      else setError(err instanceof ApiError && err.message ? err.message : t('settings.security.password.changeFailed'))
    } finally {
      setBusy(false)
    }
  }

  return (
    <form className="flex flex-col gap-3" onSubmit={(event) => void handleSubmit(event)}>
      <div className="flex flex-col gap-1.5">
        <Label htmlFor={`${id}-next`}>{t('settings.security.password.new')}</Label>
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
        <Label htmlFor={`${id}-repeat`}>{t('settings.security.password.repeat')}</Label>
        <Input
          id={`${id}-repeat`}
          type="password"
          autoComplete="new-password"
          required
          value={repeat}
          onChange={(event) => setRepeat(event.target.value)}
        />
      </div>
      <UnavailableIf reason={offlineReason}>
        <Button type="submit" disabled={busy} className="w-full">
          {t('settings.security.password.submit')}
        </Button>
      </UnavailableIf>
    </form>
  )
}

function useRecoveryAddress(): [RecoveryAddressState, () => void] {
  const [current, setCurrent] = useState<RecoveryAddressState['current']>(null)
  const [reason, setReason] = useState<string | null>(null)

  const load = useCallback(() => {
    getRecoveryAddress()
      .then(setCurrent)
      .catch((err: unknown) => {
        if (err instanceof ApiError && err.code === 'unsupported') {
          setReason(translate('settings.security.recovery.needsMail'))
        } else {
          console.warn('Could not load the recovery address', err)
          setReason(translate('settings.security.unavailable'))
        }
      })
  }, [])

  useEffect(load, [load])

  return [{ current, reason }, load]
}

function RecoveryAddressRow({ recovery: { current, reason }, onSaved }: { recovery: RecoveryAddressState; onSaved: () => void }) {
  const t = useT()
  const [open, setOpen] = useState(false)

  const detail =
    reason ??
    (current === null
      ? ' '
      : `${current.address ?? t('settings.security.recovery.none')}${
          current.pending !== null ? ` · ${t('settings.security.recovery.waiting', { address: current.pending })}` : ''
        }`)

  return (
    <Row title={t('settings.security.recovery.title')} detail={detail}>
      <Button type="button" variant="outline" size="sm" disabled={reason !== null || current === null} onClick={() => setOpen(true)}>
        {current?.address ? t('settings.security.recovery.change') : t('settings.security.recovery.add')}
      </Button>
      <VerifyDialog
        open={open}
        onOpenChange={setOpen}
        action="change_recovery"
        title={current?.address ? t('settings.security.recovery.changeTitle') : t('settings.security.recovery.addTitle')}
      >
        {(step) => <NewRecoveryStep step={step} onSaved={onSaved} />}
      </VerifyDialog>
    </Row>
  )
}

function NewRecoveryStep({ step, onSaved }: { step: VerifiedStep; onSaved: () => void }) {
  const t = useT()
  const offlineReason = useOfflineReason()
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
      notify({ tone: 'success', text: t('settings.security.recovery.linkSent'), startedAt })
      onSaved()
      step.close()
    } catch (err) {
      if (needsReverifying(err, step)) return
      if (err instanceof ApiError && err.code === 'last_factor') setError(t('settings.security.recovery.lastFactor'))
      else setError(err instanceof ApiError && err.message ? err.message : t('settings.security.recovery.saveFailed'))
    } finally {
      setBusy(false)
    }
  }

  return (
    <form className="flex flex-col gap-3" onSubmit={(event) => void handleSubmit(event)}>
      <div className="flex flex-col gap-1.5">
        <Label htmlFor={`${id}-address`}>{t('settings.security.recovery.title')}</Label>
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
      <UnavailableIf reason={offlineReason}>
        <Button type="submit" disabled={busy} className="w-full">
          {t('settings.security.recovery.send')}
        </Button>
      </UnavailableIf>
    </form>
  )
}

function TwoFactorRow() {
  const t = useT()
  const { session, setTwoFactorEnabled } = useSession()
  const enabled = session.status === 'authenticated' && session.twoFactorEnabled
  const [dialog, setDialog] = useState<'on' | 'off' | 'codes' | null>(null)
  const close = (open: boolean) => {
    if (!open) setDialog(null)
  }

  return (
    <Row title={t('settings.security.twoFactor.title')} detail={enabled ? t('settings.choice.on') : t('settings.choice.off')}>
      {enabled ? (
        <>
          <Button type="button" variant="outline" size="sm" onClick={() => setDialog('codes')}>
            {t('settings.security.twoFactor.newCodes')}
          </Button>
          <Button type="button" variant="outline" size="sm" onClick={() => setDialog('off')}>
            {t('settings.security.twoFactor.turnOff')}
          </Button>
        </>
      ) : (
        <Button type="button" variant="outline" size="sm" onClick={() => setDialog('on')}>
          {t('settings.security.twoFactor.turnOn')}
        </Button>
      )}
      <VerifyDialog open={dialog === 'on'} onOpenChange={close} action="two_factor_on" title={t('settings.security.twoFactor.turnOnTitle')}>
        {(step) => <EnrollStep step={step} onEnabled={() => setTwoFactorEnabled(true)} />}
      </VerifyDialog>
      <VerifyDialog open={dialog === 'off'} onOpenChange={close} action="two_factor_manage" title={t('settings.security.twoFactor.turnOffTitle')}>
        {(step) => <TurnOffStep step={step} onDisabled={() => setTwoFactorEnabled(false)} />}
      </VerifyDialog>
      <VerifyDialog open={dialog === 'codes'} onOpenChange={close} action="two_factor_manage" title={t('settings.security.twoFactor.newCodes')}>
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

function EnrollStep({ step, onEnabled }: { step: VerifiedStep; onEnabled: () => void }) {
  const t = useT()
  const offlineReason = useOfflineReason()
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
        if (!needsReverifying(err, step)) setError(translate('settings.security.twoFactor.startFailed'))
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
      setError(err instanceof ApiError && err.code === 'invalid_code' ? t('settings.security.twoFactor.codeRejected') : t('settings.security.twoFactor.verifyFailed'))
    } finally {
      setBusy(false)
    }
  }

  if (codes !== null) return <RecoveryCodesView codes={codes} doneLabel={t('settings.security.twoFactor.done')} onDone={step.close} />
  if (uri === null) return error !== null ? <Notice tone="danger">{error}</Notice> : <p className="text-sm text-muted-foreground">{t('settings.security.twoFactor.starting')}</p>

  return (
    <form className="flex flex-col gap-3" onSubmit={(event) => void handleSubmit(event)}>
      <p className="text-sm text-muted-foreground">{t('settings.security.twoFactor.scan')}</p>
      {qr !== null && <img src={qr} alt={t('settings.security.twoFactor.qrAlt')} className="mx-auto size-44" />}
      <div className="flex flex-col gap-1.5">
        <Label htmlFor={`${id}-key`}>{t('settings.security.twoFactor.setupKey')}</Label>
        <Input id={`${id}-key`} readOnly value={new URL(uri).searchParams.get('secret') ?? uri} onFocus={(event) => event.target.select()} />
      </div>
      <div className="flex flex-col gap-1.5">
        <Label htmlFor={`${id}-code`}>{t('settings.security.twoFactor.code')}</Label>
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
      <UnavailableIf reason={offlineReason}>
        <Button type="submit" disabled={busy} className="w-full">
          {t('settings.security.twoFactor.turnOn')}
        </Button>
      </UnavailableIf>
    </form>
  )
}

function TurnOffStep({ step, onDisabled }: { step: VerifiedStep; onDisabled: () => void }) {
  const t = useT()
  const [error, setError] = useState<string | null>(null)
  const notify = useNotify()

  useOnce(() => {
    const startedAt = Date.now()
    disableTwoFactor(step.grant)
      .then(() => {
        onDisabled()
        notify({ tone: 'success', text: translate('settings.security.twoFactor.turnedOff'), startedAt })
        step.close()
      })
      .catch((err: unknown) => {
        if (!needsReverifying(err, step)) setError(translate('settings.security.twoFactor.turnOffFailed'))
      })
  })

  return error !== null ? <Notice tone="danger">{error}</Notice> : <p className="text-sm text-muted-foreground">{t('settings.security.twoFactor.turningOff')}</p>
}

function NewCodesStep({ step }: { step: VerifiedStep }) {
  const t = useT()
  const [codes, setCodes] = useState<string[] | null>(null)
  const [error, setError] = useState<string | null>(null)

  useOnce(() => {
    regenerateRecoveryCodes(step.grant)
      .then(({ recoveryCodes }) => setCodes(recoveryCodes))
      .catch((err: unknown) => {
        if (!needsReverifying(err, step)) setError(translate('settings.security.twoFactor.codesFailed'))
      })
  })

  if (codes !== null) return <RecoveryCodesView codes={codes} doneLabel={t('settings.security.twoFactor.done')} onDone={step.close} />
  return error !== null ? <Notice tone="danger">{error}</Notice> : <p className="text-sm text-muted-foreground">{t('settings.security.twoFactor.makingCodes')}</p>
}
