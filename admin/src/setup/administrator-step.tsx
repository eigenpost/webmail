/**
 * The first administrator. On the mail server Imapio installed, a new mailbox with its password (typed
 * twice, as everywhere a password is chosen); on an existing server, signing in with a mailbox there.
 * Either way the person is signed in here once it's done. Where the server's shortest password is known,
 * the field says so and a shorter one is caught before it is sent.
 */
import { useEffect, useId, useState, type FormEvent } from 'react'
import { ApiError, setAccessToken, setupAdministrator } from '@imapio/api'
import type { LoginResult } from '@imapio/api/types'
import { Button } from '@imapio/ui/components/button'
import { Input } from '@imapio/ui/components/input'
import { Label } from '@imapio/ui/components/label'
import { Notice } from '@imapio/ui/components/notice'
import { useSession } from '@imapio/session/use-session'
import { SetupActions, SetupShell } from '@/setup/setup-shell'
import { isSetupOver, needsCode, setupErrorText } from '@/setup/setup-errors'
import { isPattern } from '@/patterns'
import { useT } from '@/i18n'

type Field = 'address' | 'password' | 'repeat' | 'form'

export function AdministratorStep({
  bundled,
  passwordMinLength,
  onDone,
  onBack,
  onCodeNeeded,
  onOver,
}: {
  bundled: boolean
  /** The shortest password the server takes; `null` when unknown. */
  passwordMinLength: number | null
  onDone: (address: string, password: string) => void
  onBack: () => void
  onCodeNeeded: () => void
  onOver: () => void
}) {
  const t = useT()
  const id = useId()
  const { setAuthenticated, setTwoFactorPending } = useSession()
  const [address, setAddress] = useState('')
  const [password, setPassword] = useState('')
  const [repeat, setRepeat] = useState('')
  const [error, setError] = useState<{ field: Field; text: string } | null>(null)
  const [busy, setBusy] = useState(false)

  // A failed submit puts focus on the field to fix, or on the form's own error, never on the page.
  useEffect(() => {
    if (error === null) return
    document.getElementById(error.field === 'form' ? `${id}-form-error` : `${id}-${error.field}`)?.focus()
  }, [error, id])

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const typed = address.trim().toLowerCase()
    if (!typed.includes('@') || !isPattern(typed)) {
      setError({ field: 'address', text: t('admin.setup.administrator.addressInvalid') })
      return
    }
    if (password === '') {
      setError({ field: 'password', text: t('admin.setup.administrator.passwordNeeded') })
      return
    }
    if (passwordMinLength !== null && [...password].length < passwordMinLength) {
      setError({ field: 'password', text: t('admin.setup.administrator.passwordShort', { count: passwordMinLength }) })
      return
    }
    if (bundled && password !== repeat) {
      setError({ field: 'repeat', text: t('auth.errors.passwordsMismatch') })
      return
    }
    setBusy(true)
    setError(null)
    let result: LoginResult
    try {
      result = await setupAdministrator(typed, password)
    } catch (err) {
      setBusy(false)
      if (isSetupOver(err)) onOver()
      else if (needsCode(err)) onCodeNeeded()
      else if (err instanceof ApiError && err.code === 'password_rejected') setError({ field: 'password', text: err.message })
      else if (err instanceof ApiError && err.code === 'invalid_credentials') setError({ field: 'form', text: t('auth.login.wrongCredentials') })
      else setError({ field: 'form', text: setupErrorText(err, 'admin.setup.administrator.failed') })
      return
    }
    setBusy(false)
    if (result.status === 'two_factor_required') {
      // The mailbox already had Imapio's two-factor: the sign-in screen asks for the code.
      setTwoFactorPending(result.pendingLoginToken)
      onDone(typed, password)
      return
    }
    setAccessToken(result.accessToken)
    setAuthenticated(result.userId, true, false)
    onDone(typed, password)
  }

  const describedBy = (field: Field) => (error?.field === field ? `${id}-${field}-error` : undefined)
  const fieldError = (field: Field) =>
    error?.field === field && (
      <p id={`${id}-${field}-error`} role="alert" className="text-sm text-destructive">
        {error.text}
      </p>
    )

  return (
    <SetupShell screen="administrator" title={bundled ? t('admin.setup.administrator.title') : t('admin.setup.administrator.signInTitle')}>
      <form className="flex flex-col gap-4" noValidate onSubmit={(event) => void handleSubmit(event)}>
        {error?.field === 'form' && (
          <div id={`${id}-form-error`} tabIndex={-1} className="outline-none">
            <Notice tone="danger">{error.text}</Notice>
          </div>
        )}
        <div className="flex flex-col gap-1.5">
          <Label htmlFor={`${id}-address`}>{t('admin.address')}</Label>
          <Input
            id={`${id}-address`}
            type="email"
            dir="ltr"
            autoFocus
            autoComplete={bundled ? 'off' : 'username'}
            autoCapitalize="none"
            spellCheck={false}
            value={address}
            aria-invalid={error?.field === 'address'}
            aria-describedby={describedBy('address')}
            onChange={(event) => setAddress(event.target.value)}
          />
          {fieldError('address')}
        </div>
        <div className="flex flex-col gap-1.5">
          <Label htmlFor={`${id}-password`}>
            {t('auth.fields.password')}
            {passwordMinLength !== null && (
              <span className="font-normal text-muted-foreground">{t('admin.setup.administrator.minLength', { count: passwordMinLength })}</span>
            )}
          </Label>
          <Input
            id={`${id}-password`}
            type="password"
            autoComplete={bundled ? 'new-password' : 'current-password'}
            value={password}
            aria-invalid={error?.field === 'password'}
            aria-describedby={describedBy('password')}
            onChange={(event) => setPassword(event.target.value)}
          />
          {fieldError('password')}
        </div>
        {bundled && (
          <div className="flex flex-col gap-1.5">
            <Label htmlFor={`${id}-repeat`}>{t('auth.invite.repeatPassword')}</Label>
            <Input
              id={`${id}-repeat`}
              type="password"
              autoComplete="new-password"
              value={repeat}
              aria-invalid={error?.field === 'repeat'}
              aria-describedby={describedBy('repeat')}
              onChange={(event) => setRepeat(event.target.value)}
            />
            {fieldError('repeat')}
          </div>
        )}
        <SetupActions
          back={
            <Button type="button" variant="ghost" disabled={busy} onClick={onBack}>
              {t('admin.setup.back')}
            </Button>
          }
        >
          <Button type="submit" disabled={busy}>
            {busy
              ? bundled
                ? t('admin.setup.administrator.creating')
                : t('auth.actions.signingIn')
              : bundled
                ? t('admin.setup.administrator.create')
                : t('auth.actions.signIn')}
          </Button>
        </SetupActions>
      </form>
    </SetupShell>
  )
}
