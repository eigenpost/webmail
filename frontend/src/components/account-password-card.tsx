/**
 * What an account shows when its mail server no longer takes the stored password (it was
 * changed elsewhere). With the password refused there's no mail, no folders and no sending, so
 * it stands alone, like the sign-in page and built the same way: the new password, tried at the
 * mail server and stored when it works, and the ways out: another account, or signing out.
 *
 * An account that signs in through Google or Microsoft has no password to type: when the
 * provider withdrew its grant, the card offers that provider's sign-in again instead.
 */
import { useEffect, useId, useState, type FormEvent } from 'react'
import { AuthShell } from '@eigenpost/session/auth-shell'
import { ProviderButton } from '@eigenpost/session/provider-buttons'
import { Button } from '@eigenpost/ui/components/button'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from '@eigenpost/ui/components/dropdown-menu'
import { Input } from '@eigenpost/ui/components/input'
import { Label } from '@eigenpost/ui/components/label'
import { Notice } from '@eigenpost/ui/components/notice'
import { Separator } from '@eigenpost/ui/components/separator'
import { useAccountSwitch } from '@/context/account-switch-context'
import { useSession } from '@/hooks/use-session'
import { useT, type Translate } from '@/i18n'
import { accountAddress } from '@/lib/account-address'
import { ApiError, logout, updateAccountPassword } from '@/lib/api'
import type { AccountListItem, SignInProvider } from '@eigenpost/api/types'
import { tooManyAttemptsText } from '@eigenpost/session/sign-in-messages'

export interface AccountPasswordCardProps {
  accountId: string
  address: string
  /** The person's other accounts, from the list the mail screen already holds. */
  otherAccounts: AccountListItem[]
  /** The mail server took the password. */
  onUpdated: () => void
  /** Set when the account signs in through a provider rather than with a password. */
  provider?: SignInProvider | null
}

function errorText(err: unknown, t: Translate): string {
  if (err instanceof ApiError) {
    if (err.code === 'invalid_credentials') return t('auth.accountPassword.wrongPassword')
    if (err.code === 'imap_unavailable') return t('auth.accountPassword.mailServerUnreachable')
    if (err.code === 'too_many_attempts') return tooManyAttemptsText(err.retryAfterSeconds)
  }
  // `fetch` got no answer: Eigenpost itself is down or the device is offline.
  if (err instanceof TypeError) return t('auth.errors.serverUnreachable')
  console.error('Password update failed', err)
  return t('auth.errors.signInFailed')
}

export function AccountPasswordCard({ accountId, address, otherAccounts, onUpdated, provider = null }: AccountPasswordCardProps) {
  const [password, setPassword] = useState('')
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<string | null>(null)
  // While the server refuses more tries, Sign in stays off until the time it gave has passed.
  const [lockedUntil, setLockedUntil] = useState<number | null>(null)
  const [signingOut, setSigningOut] = useState(false)
  const formId = useId()
  const t = useT()
  const { requestAccountSwitch } = useAccountSwitch()
  const { setUnauthenticated } = useSession()

  useEffect(() => {
    if (lockedUntil === null) return
    const timer = window.setTimeout(() => setLockedUntil(null), Math.max(0, lockedUntil - Date.now()))
    return () => window.clearTimeout(timer)
  }, [lockedUntil])

  const busy = pending || signingOut

  async function submit(event: FormEvent) {
    event.preventDefault()
    if (busy || lockedUntil !== null || password === '') return
    setPending(true)
    setError(null)
    try {
      await updateAccountPassword(accountId, password)
      onUpdated()
    } catch (err) {
      setError(errorText(err, t))
      if (err instanceof ApiError && err.code === 'too_many_attempts') {
        setLockedUntil(Date.now() + Math.max(1, err.retryAfterSeconds ?? 60) * 1000)
      }
      setPending(false)
    }
  }

  async function signOut() {
    setSigningOut(true)
    try {
      await logout()
    } catch (err) {
      // Signed out here regardless: a failed request must not leave the session usable.
      console.warn('Sign-out request failed; signed out locally', err)
    } finally {
      setUnauthenticated()
    }
  }

  return (
    <AuthShell
      title={provider !== null ? t('auth.provider.signInAgain') : t('auth.accountPassword.title')}
      subtitle={provider !== null ? address : undefined}
    >
      {error !== null && (
        <Notice tone="danger" className="mb-4">
          {error}
        </Notice>
      )}
      {provider !== null ? (
        <ProviderButton
          provider={provider}
          intent="reauth"
          account={accountId}
          email={address}
          variant="default"
          className="w-full"
          disabled={busy}
        />
      ) : (
        <form id={formId} className="flex flex-col gap-3" onSubmit={(event) => void submit(event)}>
          <div className="flex flex-col gap-1.5">
            <Label htmlFor={`${formId}-email`}>{t('auth.fields.email')}</Label>
            {/* Read-only, but a real field: password managers pair the new password with it. */}
            <Input id={`${formId}-email`} type="email" value={address} readOnly autoComplete="username" />
          </div>
          <div className="flex flex-col gap-1.5">
            <Label htmlFor={`${formId}-password`}>{t('auth.fields.password')}</Label>
            <Input
              id={`${formId}-password`}
              type="password"
              required
              autoComplete="current-password"
              autoFocus
              value={password}
              onChange={(event) => {
                setPassword(event.target.value)
                // A lockout keeps its message: it says why Sign in is off.
                if (lockedUntil === null) setError(null)
              }}
              disabled={busy}
            />
          </div>
          <Button type="submit" className="mt-2 w-full" disabled={busy || lockedUntil !== null}>
            {pending ? t('auth.actions.signingIn') : t('auth.actions.signIn')}
          </Button>
        </form>
      )}
      <div className="my-4 flex items-center gap-3 text-xs text-muted-foreground">
        <Separator className="flex-1" />
        {t('auth.accountPassword.or')}
        <Separator className="flex-1" />
      </div>
      <div className="flex gap-2">
        {otherAccounts.length > 0 && (
          <DropdownMenu>
            <DropdownMenuTrigger render={<Button type="button" variant="outline" className="flex-1" disabled={busy} />}>
              {t('auth.accountPassword.switchAccount')}
            </DropdownMenuTrigger>
            <DropdownMenuContent align="start" className="w-auto min-w-(--anchor-width)">
              {otherAccounts.map((account) => (
                <DropdownMenuItem key={account.id} onClick={() => requestAccountSwitch(account.id)}>
                  {accountAddress(account)}
                </DropdownMenuItem>
              ))}
            </DropdownMenuContent>
          </DropdownMenu>
        )}
        <Button type="button" variant="outline" className="flex-1" disabled={busy} onClick={() => void signOut()}>
          {signingOut ? t('auth.accountPassword.signingOut') : t('auth.accountPassword.signOut')}
        </Button>
      </div>
    </AuthShell>
  )
}
