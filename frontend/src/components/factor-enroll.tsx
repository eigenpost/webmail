/**
 * Adding a second factor kept by the bundled mail server, shared by the setup page after sign-in and
 * Settings → Security: an authenticator app (QR code, setup key, a code from the app), a passkey (the
 * browser makes one), each with a name, or an email code (a code sent to the recovery address), and the
 * recovery codes shown once with the first factor.
 * `start` begins the enrollment with whatever proof the place has (a grant, or none during setup).
 */
import { useEffect, useId, useState, type FormEvent } from 'react'
import QRCode from 'qrcode'
import { CheckIcon, CopyIcon, DownloadIcon } from 'lucide-react'
import type { AddedFactor, EmailFactorStart, PasskeyFactorStart, TotpFactorStart } from '@eigenpost/api/types'
import { createPasskey, passkeyCancelled } from '@eigenpost/session/passkey'
import { Button } from '@eigenpost/ui/components/button'
import { Input } from '@eigenpost/ui/components/input'
import { Label } from '@eigenpost/ui/components/label'
import { Notice } from '@eigenpost/ui/components/notice'
import { Skeleton } from '@eigenpost/ui/components/skeleton'
import { UnavailableIf } from '@eigenpost/ui/components/unavailable'
import { useCopyText } from '@eigenpost/ui/hooks/use-copy-text'
import { useOfflineReason } from '@/context/connection-context'
import { useOnce } from '@/hooks/use-once'
import { ApiError, finishEmailFactor, finishPasskeyFactor, finishTotpFactor } from '@/lib/api'
import { t as translate, useT } from '@/i18n'

/** The longest name a factor takes. */
export const FACTOR_NAME_MAX = 64

/** The recovery codes as a file: one per line, for a password manager or a printer. */
function downloadCodes(codes: string[]) {
  const url = URL.createObjectURL(new Blob([codes.join('\n') + '\n'], { type: 'text/plain;charset=utf-8' }))
  const link = document.createElement('a')
  link.href = url
  link.download = 'recovery-codes.txt'
  link.click()
  URL.revokeObjectURL(url)
}

/** The recovery codes, the one time they are seen, with Copy and Download to keep them. */
export function RecoveryCodesView({ codes, doneLabel, onDone }: { codes: string[]; doneLabel: string; onDone: () => void }) {
  const t = useT()
  const copy = useCopyText()
  const [copied, setCopied] = useState(false)
  return (
    <div className="flex flex-col gap-3">
      <p className="text-sm text-muted-foreground">{t('auth.setup.codesSaveNow')}</p>
      <ul className="grid grid-cols-2 gap-1 rounded-lg border p-3 font-mono text-sm select-all" dir="ltr">
        {codes.map((code) => (
          <li key={code}>{code}</li>
        ))}
      </ul>
      <div className="grid grid-cols-2 gap-2">
        <Button
          type="button"
          variant="outline"
          onClick={() =>
            void copy(codes.join('\n')).then((done) => {
              if (done) setCopied(true)
            })
          }
        >
          {copied ? <CheckIcon /> : <CopyIcon />}
          {copied ? t('auth.setup.codesCopied') : t('auth.setup.copyCodes')}
        </Button>
        <Button type="button" variant="outline" onClick={() => downloadCodes(codes)}>
          <DownloadIcon />
          {t('auth.setup.downloadCodes')}
        </Button>
      </div>
      <Button type="button" className="w-full" autoFocus onClick={onDone}>
        {doneLabel}
      </Button>
    </div>
  )
}

interface EnrollProps<Start> {
  start: () => Promise<Start>
  onAdded: (added: AddedFactor) => void
  /** A refusal the place handles itself, as a grant gone stale; true when it did. */
  onRefused?: (err: unknown) => boolean
}

/** What a refused name, code or passkey says; `null` for anything else. */
function refusalText(err: unknown): string | null {
  if (!(err instanceof ApiError)) return null
  if (err.code === 'invalid_code') return translate('auth.setup.codeRejected')
  if (err.code === 'invalid_credential') return translate('auth.setup.passkeyRejected')
  if (err.code === 'invalid_request' && err.field === 'name') return translate('auth.setup.nameLength', { count: FACTOR_NAME_MAX })
  return null
}

function validName(name: string): boolean {
  const typed = name.trim()
  return typed !== '' && typed.length <= FACTOR_NAME_MAX
}

function Starting() {
  const t = useT()
  return (
    <div role="status" className="flex flex-col gap-2">
      <span className="sr-only">{t('auth.setup.starting')}</span>
      <Skeleton className="mx-auto size-44" />
      <Skeleton className="h-9 w-full" />
    </div>
  )
}

/** Begins once on mount; the answer, or the failure's words once the place has had its say. */
function useStart<Start>(start: () => Promise<Start>, onRefused: ((err: unknown) => boolean) | undefined) {
  const [started, setStarted] = useState<Start | null>(null)
  const [error, setError] = useState<string | null>(null)
  useOnce(() => {
    start()
      .then(setStarted)
      .catch((err: unknown) => {
        if (onRefused?.(err) === true) return
        console.warn('Could not start adding a second factor', err)
        setError(err instanceof ApiError && err.message ? err.message : translate('auth.setup.startFailed'))
      })
  })
  return { started, error }
}

/** An authenticator app: the QR code and key, a name, and a code from the app to finish. */
export function TotpEnroll({ start, onAdded, onRefused }: EnrollProps<TotpFactorStart>) {
  const t = useT()
  const id = useId()
  const offlineReason = useOfflineReason()
  const { started, error: startError } = useStart(start, onRefused)
  const [qr, setQr] = useState<string | null>(null)
  const [name, setName] = useState(() => translate('auth.setup.app'))
  const [code, setCode] = useState('')
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)

  const uri = started?.provisioningUri ?? null
  useEffect(() => {
    if (uri === null) return
    let live = true
    QRCode.toDataURL(uri).then(
      (url) => {
        if (live) setQr(url)
      },
      (err: unknown) => console.warn('Could not draw the QR code', err),
    )
    return () => {
      live = false
    }
  }, [uri])

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (started === null) return
    if (!validName(name)) {
      setError(t('auth.setup.nameLength', { count: FACTOR_NAME_MAX }))
      return
    }
    setError(null)
    setBusy(true)
    try {
      onAdded(await finishTotpFactor({ enrollToken: started.enrollToken, code: code.trim(), name: name.trim() }))
    } catch (err) {
      if (onRefused?.(err) === true) return
      setError(refusalText(err) ?? (err instanceof ApiError && err.message ? err.message : t('auth.setup.failed')))
    } finally {
      setBusy(false)
    }
  }

  if (startError !== null) return <Notice tone="danger">{startError}</Notice>
  if (started === null) return <Starting />

  return (
    <form className="flex flex-col gap-3" onSubmit={(event) => void handleSubmit(event)}>
      <p className="text-sm text-muted-foreground">{t('auth.setup.scan')}</p>
      {qr === null ? (
        <Skeleton className="mx-auto size-44" />
      ) : (
        <img src={qr} alt={t('auth.setup.qrAlt')} className="mx-auto size-44 rounded-md bg-white p-1" />
      )}
      <div className="flex flex-col gap-1.5">
        <Label htmlFor={`${id}-key`}>{t('auth.setup.setupKey')}</Label>
        <Input
          id={`${id}-key`}
          readOnly
          dir="ltr"
          spellCheck={false}
          className="font-mono"
          value={started.secret}
          onFocus={(event) => event.target.select()}
        />
      </div>
      <div className="flex flex-col gap-1.5">
        <Label htmlFor={`${id}-name`}>{t('auth.setup.name')}</Label>
        <Input
          id={`${id}-name`}
          required
          autoComplete="off"
          maxLength={FACTOR_NAME_MAX}
          value={name}
          onChange={(event) => setName(event.target.value)}
        />
      </div>
      <div className="flex flex-col gap-1.5">
        <Label htmlFor={`${id}-code`}>{t('auth.setup.code')}</Label>
        <Input
          id={`${id}-code`}
          inputMode="numeric"
          autoComplete="one-time-code"
          autoFocus
          required
          className="font-mono tabular-nums"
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
          {t('auth.setup.add')}
        </Button>
      </UnavailableIf>
    </form>
  )
}

/**
 * A passkey: a name, then the browser makes one. The enrollment begins on mount, so the click on
 * Create passkey goes straight to the browser (some ask for it to follow a click closely).
 */
export function PasskeyEnroll({ start, onAdded, onRefused }: EnrollProps<PasskeyFactorStart>) {
  const t = useT()
  const id = useId()
  const offlineReason = useOfflineReason()
  const { started, error: startError } = useStart(start, onRefused)
  const [name, setName] = useState(() => translate('auth.setup.passkey'))
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (started === null) return
    if (!validName(name)) {
      setError(t('auth.setup.nameLength', { count: FACTOR_NAME_MAX }))
      return
    }
    setError(null)
    setBusy(true)
    try {
      const credential = await createPasskey(started.options)
      onAdded(await finishPasskeyFactor({ enrollToken: started.enrollToken, credential, name: name.trim() }))
    } catch (err) {
      if (passkeyCancelled(err) || onRefused?.(err) === true) return
      setError(refusalText(err) ?? (err instanceof ApiError && err.message ? err.message : t('auth.setup.failed')))
    } finally {
      setBusy(false)
    }
  }

  if (startError !== null) return <Notice tone="danger">{startError}</Notice>

  return (
    <form className="flex flex-col gap-3" onSubmit={(event) => void handleSubmit(event)}>
      <div className="flex flex-col gap-1.5">
        <Label htmlFor={`${id}-name`}>{t('auth.setup.name')}</Label>
        <Input
          id={`${id}-name`}
          required
          autoFocus
          autoComplete="off"
          maxLength={FACTOR_NAME_MAX}
          value={name}
          aria-invalid={error !== null}
          aria-describedby={error !== null ? `${id}-error` : undefined}
          onChange={(event) => setName(event.target.value)}
        />
        {error !== null && (
          <p id={`${id}-error`} role="alert" className="text-sm text-destructive">
            {error}
          </p>
        )}
      </div>
      <UnavailableIf reason={offlineReason}>
        <Button type="submit" disabled={busy || started === null} className="w-full">
          {started === null ? t('auth.setup.starting') : t('auth.setup.createPasskey')}
        </Button>
      </UnavailableIf>
    </form>
  )
}

/**
 * An email code: a code goes to the confirmed recovery address and typing it back finishes. A person
 * without one first names where codes go; finishing confirms that address. `askAddress` when the place
 * knows there is none; otherwise the server's answer says so and the address is asked then.
 */
export function EmailEnroll({
  start,
  askAddress,
  onAdded,
  onRefused,
}: {
  start: (address?: string) => Promise<EmailFactorStart>
  askAddress: boolean
  onAdded: (added: AddedFactor) => void
  onRefused?: (err: unknown) => boolean
}) {
  const t = useT()
  const id = useId()
  const offlineReason = useOfflineReason()
  const [needsAddress, setNeedsAddress] = useState(askAddress)
  const [address, setAddress] = useState('')
  const [started, setStarted] = useState<EmailFactorStart | null>(null)
  const [startError, setStartError] = useState<string | null>(null)
  const [code, setCode] = useState('')
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)

  async function begin(to: string | undefined) {
    setError(null)
    setBusy(true)
    try {
      setStarted(await start(to))
    } catch (err) {
      if (onRefused?.(err) === true) return
      const apiCode = err instanceof ApiError ? err.code : undefined
      if (to === undefined && (apiCode === 'invalid_address' || apiCode === 'no_recovery_address')) {
        // No confirmed recovery address: ask where codes go.
        setNeedsAddress(true)
      } else if (to !== undefined && apiCode === 'invalid_address' && err instanceof ApiError) {
        setError(err.message || t('auth.setup.failed'))
      } else {
        console.warn('Could not start adding a second factor', err)
        setStartError(err instanceof ApiError && err.message ? err.message : translate('auth.setup.startFailed'))
      }
    } finally {
      setBusy(false)
    }
  }

  useOnce(() => {
    if (!askAddress) void begin(undefined)
  })

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (started === null) return
    setError(null)
    setBusy(true)
    try {
      onAdded(await finishEmailFactor({ enrollToken: started.enrollToken, code: code.trim() }))
    } catch (err) {
      if (onRefused?.(err) === true) return
      setError(refusalText(err) ?? (err instanceof ApiError && err.message ? err.message : t('auth.setup.failed')))
    } finally {
      setBusy(false)
    }
  }

  if (startError !== null) return <Notice tone="danger">{startError}</Notice>

  if (started === null && needsAddress) {
    return (
      <form
        className="flex flex-col gap-3"
        onSubmit={(event) => {
          event.preventDefault()
          void begin(address.trim())
        }}
      >
        <div className="flex flex-col gap-1.5">
          <Label htmlFor={`${id}-address`}>{t('auth.setup.sendCodesTo')}</Label>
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
            {t('auth.setup.sendCode')}
          </Button>
        </UnavailableIf>
      </form>
    )
  }

  if (started === null) {
    return (
      <div role="status" className="flex flex-col gap-2">
        <span className="sr-only">{t('auth.setup.starting')}</span>
        <Skeleton className="h-9 w-full" />
      </div>
    )
  }

  return (
    <form className="flex flex-col gap-3" onSubmit={(event) => void handleSubmit(event)}>
      <div className="flex flex-col gap-1.5">
        <Label htmlFor={`${id}-code`}>{t('auth.setup.emailCode', { address: started.address })}</Label>
        <Input
          id={`${id}-code`}
          inputMode="numeric"
          autoComplete="one-time-code"
          autoFocus
          required
          className="font-mono tabular-nums"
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
          {t('auth.setup.add')}
        </Button>
      </UnavailableIf>
    </form>
  )
}
