import { useEffect, useId, useState, type FormEvent } from 'react'
import { Link } from 'react-router'
import { AuthShell } from '@eigenpost/session/auth-shell'
import { HumanCheck, HumanCheckStatus } from '@eigenpost/session/human-check'
import { useHumanCheck } from '@eigenpost/session/use-human-check'
import { Button, buttonVariants } from '@eigenpost/ui/components/button'
import { Input } from '@eigenpost/ui/components/input'
import { Label } from '@eigenpost/ui/components/label'
import { Notice } from '@eigenpost/ui/components/notice'
import { useT } from '@/i18n'
import { ApiError, getAuthOptions, requestPasswordReset } from '@/lib/api'

/**
 * `/forgot-password`: the answer is the same for every address, known or not. With the human check on,
 * the request waits for a Turnstile token; every answer spends it.
 */
export function ForgotPasswordScreen() {
  const [email, setEmail] = useState('')
  const [sent, setSent] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const [available, setAvailable] = useState(true)
  const [siteKey, setSiteKey] = useState<string | null>(null)
  const humanCheck = useHumanCheck(available ? siteKey : null)
  const id = useId()
  const t = useT()

  useEffect(() => {
    let cancelled = false
    getAuthOptions()
      .then((options) => {
        if (cancelled) return
        setAvailable(options.forgotPassword)
        setSiteKey(options.turnstile?.siteKey ?? null)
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
    // Enter in the field submits even while the button waits for the check.
    if (humanCheck.waiting) return
    setError(null)
    setBusy(true)
    try {
      const token = humanCheck.token
      await (token === undefined ? requestPasswordReset(email.trim()) : requestPasswordReset(email.trim(), token))
      setSent(true)
    } catch (err) {
      const code = err instanceof ApiError ? err.code : undefined
      if (code === 'too_many_attempts') setError(t('auth.forgot.tooManyRequests'))
      else if (code === 'human_check_failed') setError(t('auth.humanCheck.failed'))
      else setError(t('auth.forgot.failed'))
    } finally {
      humanCheck.renew()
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
          {available && siteKey !== null && <HumanCheck siteKey={siteKey} action="forgot-password" {...humanCheck.widget} />}
          <Button
            type="submit"
            disabled={busy || !available || humanCheck.waiting}
            aria-describedby={humanCheck.waiting ? `${id}-check` : undefined}
            className="mt-2 w-full"
          >
            {t('auth.forgot.submit')}
          </Button>
          <HumanCheckStatus id={`${id}-check`} state={humanCheck} />
        </form>
      )}
      <Link to="/login" className={buttonVariants({ variant: 'link', className: 'mt-2 w-full' })}>
        {t('auth.forgot.backToSignIn')}
      </Link>
    </AuthShell>
  )
}
