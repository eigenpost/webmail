import { useCallback, useContext, useEffect, useId, useState, type FormEvent, type ReactNode } from 'react'
import { Button } from '@eigenpost/ui/components/button'
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@eigenpost/ui/components/dialog'
import { Input } from '@eigenpost/ui/components/input'
import { Label } from '@eigenpost/ui/components/label'
import { Notice } from '@eigenpost/ui/components/notice'
import { Skeleton } from '@eigenpost/ui/components/skeleton'
import { UnavailableIf } from '@eigenpost/ui/components/unavailable'
import { getPasskey, passkeyCancelled, passkeysAvailable } from '@eigenpost/session/passkey'
import {
  ApiError,
  getVerifyOptions,
  sendVerificationCode,
  startPasskeyVerification,
  verifyAction,
  type VerifyAction,
  type VerifyMethod,
  type VerifyOptions,
} from '@/lib/api'
import { useT } from '@/i18n'
import { FactorUseContext } from '@/lib/factor-use'

export interface VerifiedStep {
  /** Proof for the action: valid once, for a few minutes. */
  grant: string
  /** The action is finished. */
  close: () => void
  /** The proof was refused: ask again, with this message. */
  reverify: (message: string, method?: VerifyMethod) => void
}

interface VerifyDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  action: VerifyAction
  title: string
  /** The action itself, shown once the person has verified. */
  children: (step: VerifiedStep) => ReactNode
}

/**
 * The one modal for every action that needs verifying: it asks who you are, then shows the action.
 * Its content is only mounted while open, so each opening starts over.
 */
export function VerifyDialog({ open, onOpenChange, action, title, children }: VerifyDialogProps) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{title}</DialogTitle>
        </DialogHeader>
        <VerifySteps action={action} close={() => onOpenChange(false)}>
          {children}
        </VerifySteps>
      </DialogContent>
    </Dialog>
  )
}

interface VerifyStepsProps {
  action: VerifyAction
  close: () => void
  children: (step: VerifiedStep) => ReactNode
}

/** The modal's steps without the modal, for a dialog that asks something before verifying. */
export function VerifySteps({ action, close, children }: VerifyStepsProps) {
  const [options, setOptions] = useState<VerifyOptions | null>(null)
  const [loadFailed, setLoadFailed] = useState(false)
  const [method, setMethod] = useState<VerifyMethod | null>(null)
  const [secret, setSecret] = useState('')
  const [grant, setGrant] = useState<string | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const [codeSent, setCodeSent] = useState(false)
  const id = useId()
  const t = useT()
  const factorUsed = useContext(FactorUseContext)

  useEffect(() => {
    let cancelled = false
    getVerifyOptions(action)
      .then((answer) => {
        if (cancelled) return
        setOptions(answer)
        // A passkey first when the person has one and this browser can use it: one touch, nothing typed.
        // Without passkeys in this browser, another way first; the passkey stays offered, disabled with why.
        const canPasskey = passkeysAvailable() && answer.methods.includes('passkey')
        const usable = answer.methods.filter((m) => m !== 'passkey')
        setMethod(canPasskey ? 'passkey' : (usable[0] ?? answer.methods[0] ?? null))
      })
      .catch((err: unknown) => {
        console.warn('Could not load the ways to verify', err)
        if (!cancelled) setLoadFailed(true)
      })
    return () => {
      cancelled = true
    }
  }, [action])

  const reverify = useCallback((message: string, next?: VerifyMethod) => {
    setGrant(null)
    setSecret('')
    setError(message)
    if (next) setMethod(next)
  }, [])

  async function sendCode() {
    setError(null)
    setBusy(true)
    try {
      await sendVerificationCode()
      setCodeSent(true)
    } catch (err) {
      setError(
        err instanceof ApiError && err.code === 'too_many_attempts'
          ? t('auth.verify.tooManyCodes')
          : t('auth.verify.sendFailed'),
      )
    } finally {
      setBusy(false)
    }
  }

  function choose(next: VerifyMethod) {
    setMethod(next)
    setSecret('')
    setError(null)
    if (next === 'email') void sendCode()
  }

  /** The browser's passkey is the proof: options from the server, the browser asks, the answer is checked. */
  async function verifyWithPasskey() {
    setError(null)
    setBusy(true)
    try {
      const credential = await getPasskey(await startPasskeyVerification(action))
      setGrant(await verifyAction(action, 'passkey', JSON.stringify(credential)))
      factorUsed()
    } catch (err) {
      if (passkeyCancelled(err)) return
      const code = err instanceof ApiError ? err.code : undefined
      if (code === 'invalid_credential') setError(t('auth.verify.passkeyRejected'))
      else if (code === 'no_passkey') setError(t('auth.verify.noPasskey'))
      else if (code === 'too_many_attempts') setError(t('auth.errors.tooManyAttemptsWait'))
      else setError(t('auth.verify.failed'))
    } finally {
      setBusy(false)
    }
  }

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (method === null || method === 'passkey') return
    setError(null)
    setBusy(true)
    try {
      setGrant(await verifyAction(action, method, method === 'password' ? secret : secret.trim()))
      setSecret('')
      if (method === 'authenticator') factorUsed()
    } catch (err) {
      const code = err instanceof ApiError ? err.code : undefined
      if (code === 'invalid_password') setError(t('auth.verify.wrongPassword'))
      else if (code === 'invalid_code') setError(t('auth.errors.codeRejected'))
      else if (code === 'too_many_attempts') setError(t('auth.errors.tooManyAttemptsWait'))
      else setError(t('auth.verify.failed'))
    } finally {
      setBusy(false)
    }
  }

  if (grant !== null) return <>{children({ grant, close, reverify })}</>
  if (loadFailed) return <Notice tone="danger">{t('auth.verify.loadFailed')}</Notice>
  if (options === null) {
    return (
      <div role="status" className="flex flex-col gap-2">
        <span className="sr-only">{t('common.loading')}</span>
        <Skeleton className="h-9 w-full" />
      </div>
    )
  }
  if (method === null) return <Notice tone="neutral">{t('auth.verify.noMethod')}</Notice>

  const others = options.methods.filter((m) => m !== method)
  const otherButtons = others.map((other) => (
    <Button key={other} type="button" variant="link" disabled={busy} className="h-auto p-0" onClick={() => choose(other)}>
      {other === 'email'
        ? t('auth.verify.useEmail')
        : other === 'password'
          ? t('auth.verify.usePassword')
          : other === 'passkey'
            ? t('auth.verify.usePasskey')
            : t('auth.verify.useAuthenticator')}
    </Button>
  ))

  if (method === 'passkey') {
    return (
      <div className="flex flex-col gap-3">
        {error !== null && (
          <p role="alert" className="text-sm text-destructive">
            {error}
          </p>
        )}
        <UnavailableIf reason={passkeysAvailable() ? undefined : t('auth.passkey.unsupported')}>
          <Button type="button" autoFocus disabled={busy} className="w-full" onClick={() => void verifyWithPasskey()}>
            {t('auth.verify.passkey')}
          </Button>
        </UnavailableIf>
        {otherButtons}
      </div>
    )
  }

  const label =
    method === 'password'
      ? t('auth.fields.password')
      : method === 'email'
        ? t('auth.verify.emailCode')
        : t('auth.fields.authenticatorCode')

  return (
    <form className="flex flex-col gap-3" onSubmit={(event) => void handleSubmit(event)}>
      {method === 'email' && codeSent && (
        <p className="text-sm text-muted-foreground">{t('auth.verify.codeSent', { address: options.recoveryAddress ?? '' })}</p>
      )}
      <div className="flex flex-col gap-1.5">
        <Label htmlFor={`${id}-secret`}>{label}</Label>
        <Input
          key={method}
          id={`${id}-secret`}
          type={method === 'password' ? 'password' : 'text'}
          inputMode={method === 'password' ? undefined : 'numeric'}
          autoComplete={method === 'password' ? 'current-password' : 'one-time-code'}
          autoFocus
          required
          value={secret}
          aria-invalid={error !== null}
          aria-describedby={error !== null ? `${id}-error` : undefined}
          onChange={(event) => setSecret(event.target.value)}
        />
        {error !== null && (
          <p id={`${id}-error`} role="alert" className="text-sm text-destructive">
            {error}
          </p>
        )}
      </div>
      <Button type="submit" disabled={busy} className="w-full">
        {t('auth.verify.continue')}
      </Button>
      {otherButtons}
      {method === 'email' && codeSent && (
        <Button type="button" variant="link" disabled={busy} className="h-auto p-0" onClick={() => void sendCode()}>
          {t('auth.verify.sendAnother')}
        </Button>
      )}
    </form>
  )
}
