import { useEffect, useId, useState, type FormEvent } from 'react'
import { Link, useNavigate } from 'react-router'
import { AuthShell } from '@eigenpost/session/auth-shell'
import { Button, buttonVariants } from '@eigenpost/ui/components/button'
import { Input } from '@eigenpost/ui/components/input'
import { Label } from '@eigenpost/ui/components/label'
import { Notice } from '@eigenpost/ui/components/notice'
import { useSession } from '@/hooks/use-session'
import { useT } from '@/i18n'
import { acceptInvitation, ApiError, getSession, logout, setAccessToken } from '@/lib/api'
import { takeLinkToken } from '@/lib/link-token'

/**
 * `/invite#token=…`: the invited person chooses a password; the mailbox is created then, and
 * they arrive in it signed in. Whoever was signed in in this browser is signed out first.
 */
export function AcceptInvitationScreen() {
  const [token] = useState(takeLinkToken)
  const { session, setUnauthenticated, setAuthenticated } = useSession()
  const navigate = useNavigate()
  const [password, setPassword] = useState('')
  const [repeat, setRepeat] = useState('')
  const [error, setError] = useState<{ field: 'password' | 'form'; text: string } | null>(null)
  const [gone, setGone] = useState(token === null)
  const [busy, setBusy] = useState(false)
  const [accepted, setAccepted] = useState(false)
  const id = useId()
  const t = useT()


  const signedIn = session.status === 'authenticated'
  useEffect(() => {
    if (!signedIn || accepted) return
    logout()
      .catch((err: unknown) => console.warn('Could not sign out before accepting the invitation', err))
      .finally(setUnauthenticated)
  }, [signedIn, accepted, setUnauthenticated])

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (token === null) return
    if (password !== repeat) {
      setError({ field: 'password', text: t('auth.errors.passwordsMismatch') })
      return
    }
    setError(null)
    setBusy(true)
    try {
      await acceptInvitation(token, password)
      setAccepted(true)
      const current = await getSession()
      setAccessToken(current.accessToken)
      setAuthenticated(current.userId, current.isAdministrator, current.twoFactorEnabled)
      navigate('/', { replace: true })
    } catch (err) {
      const code = err instanceof ApiError ? err.code : undefined
      if (code === 'link_invalid') setGone(true)
      else if (code === 'password_rejected' && err instanceof ApiError) setError({ field: 'password', text: err.message })
      else if (code === 'address_taken') setError({ field: 'form', text: t('auth.invite.addressTaken') })
      else if (code === 'too_many_attempts') setError({ field: 'form', text: t('auth.errors.tooManyAttemptsWait') })
      else setError({ field: 'form', text: t('auth.invite.failed') })
    } finally {
      setBusy(false)
    }
  }

  if (gone) {
    return (
      <AuthShell title={t('auth.invite.expiredTitle')}>
        <Notice tone="neutral" className="mb-4">
          {t('auth.invite.expired')}
        </Notice>
        <Link to="/login" className={buttonVariants({ className: 'w-full' })}>
          {t('auth.actions.signIn')}
        </Link>
      </AuthShell>
    )
  }

  return (
    <AuthShell title={t('auth.invite.title')}>
      <form className="flex flex-col gap-3" onSubmit={(event) => void handleSubmit(event)}>
        {error?.field === 'form' && <Notice tone="danger">{error.text}</Notice>}
        <div className="flex flex-col gap-1.5">
          <Label htmlFor={`${id}-password`}>{t('auth.fields.password')}</Label>
          <Input
            id={`${id}-password`}
            type="password"
            autoComplete="new-password"
            required
            value={password}
            aria-invalid={error?.field === 'password'}
            aria-describedby={error?.field === 'password' ? `${id}-password-error` : undefined}
            onChange={(event) => setPassword(event.target.value)}
          />
          {error?.field === 'password' && (
            <p id={`${id}-password-error`} role="alert" className="text-sm text-destructive">
              {error.text}
            </p>
          )}
        </div>
        <div className="flex flex-col gap-1.5">
          <Label htmlFor={`${id}-repeat`}>{t('auth.invite.repeatPassword')}</Label>
          <Input
            id={`${id}-repeat`}
            type="password"
            autoComplete="new-password"
            required
            value={repeat}
            onChange={(event) => setRepeat(event.target.value)}
          />
        </div>
        <Button type="submit" disabled={busy} className="mt-2 w-full">
          {busy ? t('auth.invite.submitting') : t('auth.invite.submit')}
        </Button>
      </form>
    </AuthShell>
  )
}
