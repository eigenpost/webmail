import { useEffect, useId, useState, type FormEvent } from 'react'
import { Link, useNavigate } from 'react-router'
import { AuthShell } from '@/components/auth-shell'
import { Button, buttonVariants } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Notice } from '@/components/ui/notice'
import { useSession } from '@/hooks/use-session'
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
      setError({ field: 'password', text: "Passwords don't match." })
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
      else if (code === 'address_taken') setError({ field: 'form', text: 'This mailbox already exists.' })
      else if (code === 'too_many_attempts') setError({ field: 'form', text: 'Too many attempts. Please wait and try again.' })
      else setError({ field: 'form', text: 'Could not set up the mailbox. Please try again.' })
    } finally {
      setBusy(false)
    }
  }

  if (gone) {
    return (
      <AuthShell title="Invitation">
        <Notice tone="neutral" className="mb-4">
          This invitation has expired.
        </Notice>
        <Link to="/login" className={buttonVariants({ className: 'w-full' })}>
          Sign in
        </Link>
      </AuthShell>
    )
  }

  return (
    <AuthShell title="Choose your password">
      <form className="flex flex-col gap-3" onSubmit={(event) => void handleSubmit(event)}>
        {error?.field === 'form' && <Notice tone="danger">{error.text}</Notice>}
        <div className="flex flex-col gap-1.5">
          <Label htmlFor={`${id}-password`}>Password</Label>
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
          <Label htmlFor={`${id}-repeat`}>Repeat password</Label>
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
          {busy ? 'Setting up…' : 'Create mailbox'}
        </Button>
      </form>
    </AuthShell>
  )
}
