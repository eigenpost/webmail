import { useEffect, useState, type FormEvent } from 'react'
import { Link } from 'react-router'
import { AuthShell } from '@eigenpost/session/auth-shell'
import { Button, buttonVariants } from '@eigenpost/ui/components/button'
import { Notice } from '@eigenpost/ui/components/notice'
import { Skeleton } from '@eigenpost/ui/components/skeleton'
import { NewPasswordFields } from '@/components/new-password-fields'
import { useT } from '@/i18n'
import { ApiError, checkSetPasswordLink, setPasswordFromLink } from '@/lib/api'
import { takeLinkToken } from '@/lib/link-token'

type LinkState =
  | { state: 'checking' }
  | { state: 'ready'; address: string }
  | { state: 'invalid' }
  | { state: 'unchecked'; wait: boolean }
  | { state: 'done'; address: string }

/**
 * `/set-password#token=…`: an administrator mailed this link so the mailbox's owner chooses its password.
 * It names the mailbox first, then takes the new password twice. It never signs in: the person signs in
 * afterwards with the new password, like anyone else.
 */
export function SetPasswordScreen() {
  const [token] = useState(takeLinkToken)
  const t = useT()
  const [link, setLink] = useState<LinkState>(token === null ? { state: 'invalid' } : { state: 'checking' })
  const [round, setRound] = useState(0)
  const [next, setNext] = useState('')
  const [repeat, setRepeat] = useState('')
  const [error, setError] = useState<{ field: 'next' | 'form'; text: string } | null>(null)
  const [busy, setBusy] = useState(false)

  useEffect(() => {
    if (token === null) return
    let current = true
    checkSetPasswordLink(token)
      .then((address) => {
        if (current) setLink({ state: 'ready', address })
      })
      .catch((err: unknown) => {
        if (!current) return
        const code = err instanceof ApiError ? err.code : undefined
        if (code === 'link_invalid') setLink({ state: 'invalid' })
        else setLink({ state: 'unchecked', wait: code === 'too_many_attempts' })
      })
    return () => {
      current = false
    }
  }, [token, round])

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (token === null || link.state !== 'ready') return
    if (next !== repeat) {
      setError({ field: 'next', text: t('auth.errors.passwordsMismatch') })
      return
    }
    setError(null)
    setBusy(true)
    try {
      await setPasswordFromLink(token, next)
      setLink({ state: 'done', address: link.address })
    } catch (err) {
      const code = err instanceof ApiError ? err.code : undefined
      if (code === 'link_invalid') setLink({ state: 'invalid' })
      else if (code === 'password_rejected' && err instanceof ApiError) setError({ field: 'next', text: err.message })
      else if (code === 'imap_unavailable') setError({ field: 'form', text: t('shell.setPassword.mailServerDown') })
      else if (code === 'too_many_attempts') setError({ field: 'form', text: t('auth.errors.tooManyAttemptsWait') })
      else setError({ field: 'form', text: t('shell.setPassword.failed') })
    } finally {
      setBusy(false)
    }
  }

  const title = t('shell.setPassword.title')

  if (link.state === 'checking') {
    return (
      <AuthShell title={title}>
        <div role="status" className="flex flex-col gap-3">
          <span className="sr-only">{t('shell.setPassword.checking')}</span>
          <Skeleton className="h-9 w-full" />
          <Skeleton className="h-9 w-full" />
        </div>
      </AuthShell>
    )
  }

  if (link.state === 'unchecked') {
    return (
      <AuthShell title={title}>
        <Notice tone="danger" className="mb-4">
          {link.wait ? t('auth.errors.tooManyAttemptsWait') : t('shell.setPassword.checkFailed')}
        </Notice>
        <Button
          type="button"
          className="w-full"
          onClick={() => {
            setLink({ state: 'checking' })
            setRound((value) => value + 1)
          }}
        >
          {t('auth.session.retry')}
        </Button>
      </AuthShell>
    )
  }

  if (link.state === 'invalid' || link.state === 'done') {
    return (
      <AuthShell title={title} subtitle={link.state === 'done' ? link.address : undefined}>
        <Notice tone={link.state === 'done' ? 'success' : 'neutral'} className="mb-4">
          {link.state === 'done' ? t('shell.setPassword.done') : t('auth.errors.linkInvalid')}
        </Notice>
        <Link to="/login" className={buttonVariants({ className: 'w-full' })}>
          {t('auth.actions.signIn')}
        </Link>
      </AuthShell>
    )
  }

  return (
    <AuthShell title={title} subtitle={link.address}>
      <form className="flex flex-col gap-3" onSubmit={(event) => void handleSubmit(event)}>
        {error?.field === 'form' && <Notice tone="danger">{error.text}</Notice>}
        <NewPasswordFields
          next={next}
          repeat={repeat}
          error={error?.field === 'next' ? error.text : null}
          disabled={busy}
          onNextChange={setNext}
          onRepeatChange={setRepeat}
        />
        <Button type="submit" disabled={busy} className="mt-2 w-full">
          {t('shell.setPassword.submit')}
        </Button>
      </form>
    </AuthShell>
  )
}
