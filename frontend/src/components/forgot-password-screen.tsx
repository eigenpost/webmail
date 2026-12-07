import { useEffect, useId, useState, type FormEvent } from 'react'
import { Link } from 'react-router'
import { AuthShell } from '@eigenpost/session/auth-shell'
import { Button, buttonVariants } from '@eigenpost/ui/components/button'
import { Input } from '@eigenpost/ui/components/input'
import { Label } from '@eigenpost/ui/components/label'
import { Notice } from '@eigenpost/ui/components/notice'
import { useT } from '@/i18n'
import { ApiError, getAuthOptions, requestPasswordReset } from '@/lib/api'

/** `/forgot-password`: the answer is the same for every address, known or not. */
export function ForgotPasswordScreen() {
  const [email, setEmail] = useState('')
  const [sent, setSent] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const [available, setAvailable] = useState(true)
  const id = useId()
  const t = useT()

  useEffect(() => {
    let cancelled = false
    getAuthOptions()
      .then((options) => {
        if (!cancelled) setAvailable(options.forgotPassword)
      })
      .catch((err: unknown) => {
        // The form stays; sending it reports any failure.
        console.warn('Could not load the sign-in options', err)
      })
    return () => {
      cancelled = true
    }
  }, [])

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setError(null)
    setBusy(true)
    try {
      await requestPasswordReset(email.trim())
      setSent(true)
    } catch (err) {
      setError(
        err instanceof ApiError && err.code === 'too_many_attempts'
          ? t('auth.forgot.tooManyRequests')
          : t('auth.forgot.failed'),
      )
    } finally {
      setBusy(false)
    }
  }

  return (
    <AuthShell title={t('auth.forgot.title')}>
      {sent ? (
        <Notice tone="neutral" className="mb-4">
          {t('auth.forgot.sent')}
        </Notice>
      ) : (
        <form className="flex flex-col gap-3" onSubmit={(event) => void handleSubmit(event)}>
          {!available && <Notice tone="neutral">{t('auth.forgot.unavailable')}</Notice>}
          {error !== null && <Notice tone="danger">{error}</Notice>}
          <div className="flex flex-col gap-1.5">
            <Label htmlFor={`${id}-email`}>{t('auth.fields.email')}</Label>
            <Input
              id={`${id}-email`}
              type="email"
              required
              autoComplete="username"
              value={email}
              disabled={busy || !available}
              onChange={(event) => setEmail(event.target.value)}
            />
          </div>
          <Button type="submit" disabled={busy || !available} className="mt-2 w-full">
            {t('auth.forgot.submit')}
          </Button>
        </form>
      )}
      <Link to="/login" className={buttonVariants({ variant: 'link', className: 'mt-2 w-full' })}>
        {t('auth.forgot.backToSignIn')}
      </Link>
    </AuthShell>
  )
}
