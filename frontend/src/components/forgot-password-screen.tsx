import { useEffect, useId, useState, type FormEvent } from 'react'
import { Link } from 'react-router'
import { AuthShell } from '@/components/auth-shell'
import { Button, buttonVariants } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Notice } from '@/components/ui/notice'
import { ApiError, getAuthOptions, requestPasswordReset } from '@/lib/api'

/** `/forgot-password`: the answer is the same for every address, known or not. */
export function ForgotPasswordScreen() {
  const [email, setEmail] = useState('')
  const [sent, setSent] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const [available, setAvailable] = useState(true)
  const id = useId()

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
          ? 'Too many requests. Please wait and try again.'
          : 'Could not send the request. Please try again.',
      )
    } finally {
      setBusy(false)
    }
  }

  return (
    <AuthShell title="Forgot password">
      {sent ? (
        <Notice tone="neutral" className="mb-4">
          Check your recovery email. No mail? Ask your provider.
        </Notice>
      ) : (
        <form className="flex flex-col gap-3" onSubmit={(event) => void handleSubmit(event)}>
          {!available && <Notice tone="neutral">Password reset isn't set up here. Ask your provider.</Notice>}
          {error !== null && <Notice tone="danger">{error}</Notice>}
          <div className="flex flex-col gap-1.5">
            <Label htmlFor={`${id}-email`}>Email</Label>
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
            Send link
          </Button>
        </form>
      )}
      <Link to="/login" className={buttonVariants({ variant: 'link', className: 'mt-2 w-full' })}>
        Back to sign in
      </Link>
    </AuthShell>
  )
}
