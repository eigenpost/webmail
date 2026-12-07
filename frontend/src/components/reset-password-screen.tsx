import { useEffect, useId, useState, type FormEvent } from 'react'
import { Link } from 'react-router'
import { AuthShell } from '@eigenpost/session/auth-shell'
import { Button, buttonVariants } from '@eigenpost/ui/components/button'
import { Input } from '@eigenpost/ui/components/input'
import { Label } from '@eigenpost/ui/components/label'
import { Notice } from '@eigenpost/ui/components/notice'
import { useSession } from '@/hooks/use-session'
import { useT } from '@/i18n'
import { ApiError, logout, resetPassword } from '@/lib/api'
import { takeLinkToken } from '@/lib/link-token'

type Outcome = 'done' | 'link_invalid' | 'reset_unavailable'

/**
 * `/reset-password#token=…`: choose a new password from an emailed link. Whoever is signed in
 * in this browser is signed out first, so the reset never lands in someone else's session.
 */
export function ResetPasswordScreen() {
  const [token] = useState(takeLinkToken)
  const { session, setUnauthenticated } = useSession()
  const [next, setNext] = useState('')
  const [repeat, setRepeat] = useState('')
  const [code, setCode] = useState('')
  const [needsCode, setNeedsCode] = useState(false)
  const [error, setError] = useState<{ field: 'next' | 'code' | 'form'; text: string } | null>(null)
  const [outcome, setOutcome] = useState<Outcome | null>(token === null ? 'link_invalid' : null)
  const [busy, setBusy] = useState(false)
  const id = useId()
  const t = useT()


  const signedIn = session.status === 'authenticated'
  useEffect(() => {
    if (!signedIn) return
    logout()
      .catch((err: unknown) => console.warn('Could not sign out before the reset', err))
      .finally(setUnauthenticated)
  }, [signedIn, setUnauthenticated])

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (token === null) return
    if (next !== repeat) {
      setError({ field: 'next', text: t('auth.errors.passwordsMismatch') })
      return
    }
    setError(null)
    setBusy(true)
    try {
      await resetPassword({ token, newPassword: next, ...(needsCode ? { code: code.trim() } : {}) })
      setOutcome('done')
    } catch (err) {
      const apiCode = err instanceof ApiError ? err.code : undefined
      if (apiCode === 'two_factor_required') setNeedsCode(true)
      else if (apiCode === 'invalid_code') setError({ field: 'code', text: t('auth.errors.codeRejected') })
      else if (apiCode === 'password_rejected' && err instanceof ApiError) setError({ field: 'next', text: err.message })
      else if (apiCode === 'link_invalid' || apiCode === 'reset_unavailable') setOutcome(apiCode)
      else if (apiCode === 'too_many_attempts') setError({ field: 'form', text: t('auth.errors.tooManyAttemptsWait') })
      else setError({ field: 'form', text: t('auth.reset.failed') })
    } finally {
      setBusy(false)
    }
  }

  if (outcome !== null) {
    return (
      <AuthShell title={t('auth.reset.title')}>
        <Notice tone={outcome === 'done' ? 'success' : 'neutral'} className="mb-4">
          {outcome === 'done' && t('auth.reset.done')}
          {outcome === 'link_invalid' && t('auth.errors.linkInvalid')}
          {outcome === 'reset_unavailable' && t('auth.reset.unavailable')}
        </Notice>
        {outcome === 'link_invalid' ? (
          <Link to="/forgot-password" className={buttonVariants({ className: 'w-full' })}>
            {t('auth.reset.sendNewLink')}
          </Link>
        ) : (
          <Link to="/login" className={buttonVariants({ className: 'w-full' })}>
            {t('auth.actions.signIn')}
          </Link>
        )}
      </AuthShell>
    )
  }

  return (
    <AuthShell title={t('auth.reset.title')}>
      <form className="flex flex-col gap-3" onSubmit={(event) => void handleSubmit(event)}>
        {error?.field === 'form' && <Notice tone="danger">{error.text}</Notice>}
        <div className="flex flex-col gap-1.5">
          <Label htmlFor={`${id}-next`}>{t('auth.reset.newPassword')}</Label>
          <Input
            id={`${id}-next`}
            type="password"
            autoComplete="new-password"
            required
            value={next}
            aria-invalid={error?.field === 'next'}
            aria-describedby={error?.field === 'next' ? `${id}-next-error` : undefined}
            onChange={(event) => setNext(event.target.value)}
          />
          {error?.field === 'next' && (
            <p id={`${id}-next-error`} role="alert" className="text-sm text-destructive">
              {error.text}
            </p>
          )}
        </div>
        <div className="flex flex-col gap-1.5">
          <Label htmlFor={`${id}-repeat`}>{t('auth.reset.repeatPassword')}</Label>
          <Input
            id={`${id}-repeat`}
            type="password"
            autoComplete="new-password"
            required
            value={repeat}
            onChange={(event) => setRepeat(event.target.value)}
          />
        </div>
        {needsCode && (
          <div className="flex flex-col gap-1.5">
            <Label htmlFor={`${id}-code`}>{t('auth.fields.authenticatorCode')}</Label>
            <Input
              id={`${id}-code`}
              autoComplete="one-time-code"
              required
              autoFocus
              value={code}
              aria-invalid={error?.field === 'code'}
              aria-describedby={error?.field === 'code' ? `${id}-code-error` : undefined}
              onChange={(event) => setCode(event.target.value)}
            />
            {error?.field === 'code' && (
              <p id={`${id}-code-error`} role="alert" className="text-sm text-destructive">
                {error.text}
              </p>
            )}
          </div>
        )}
        <Button type="submit" disabled={busy} className="mt-2 w-full">
          {t('auth.reset.submit')}
        </Button>
      </form>
    </AuthShell>
  )
}
