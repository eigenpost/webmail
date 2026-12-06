/**
 * `/assistants/consent?request=<id>`: where Eigenpost's sign-in sends a web assistant's browser. The
 * person, signed in by the route first, picks the accounts and the permission, and approving or
 * denying sends the browser back to the assistant at the address the server answers with.
 */
import { useEffect, useId, useState } from 'react'
import { Link, useSearchParams } from 'react-router'
import { AuthShell } from '@eigenpost/session/auth-shell'
import { ChoiceGroup } from '@/components/preference-choice-group'
import { Button, buttonVariants } from '@eigenpost/ui/components/button'
import { Checkbox } from '@eigenpost/ui/components/checkbox'
import { Label } from '@eigenpost/ui/components/label'
import { Notice } from '@eigenpost/ui/components/notice'
import { Skeleton } from '@eigenpost/ui/components/skeleton'
import { useAccounts } from '@/hooks/use-accounts'
import { useSession } from '@/hooks/use-session'
import { useT } from '@/i18n'
import { ApiError, approveConsentRequest, denyConsentRequest, getConsentRequest, logout } from '@/lib/api'
import type { AssistantPermission, ConsentAnswer, ConsentRequest } from '@eigenpost/api/types'
import { signOutDevice } from '@/lib/push'

type Load =
  | { state: 'loading' }
  | { state: 'ready'; request: ConsentRequest }
  | { state: 'expired' }
  | { state: 'off' }
  | { state: 'failed'; message: string | null }

type FieldError = { field: 'accounts' | 'permission' | 'form'; text: string }

/** Only a web address leaves the page: anything else in `redirect` would run here. */
function isWebAddress(address: string): boolean {
  try {
    const { protocol } = new URL(address)
    return protocol === 'https:' || protocol === 'http:'
  } catch {
    return false
  }
}

/** The host of the client's own site, or null when it gave none we can read. */
function siteHost(uri: string): string | null {
  try {
    const { host } = new URL(uri)
    return host === '' ? null : host
  } catch {
    return null
  }
}

export function AssistantConsentScreen() {
  const t = useT()
  const [searchParams] = useSearchParams()
  const requestId = searchParams.get('request') ?? ''
  const [load, setLoad] = useState<Load>(requestId === '' ? { state: 'expired' } : { state: 'loading' })
  const [version, setVersion] = useState(0)

  useEffect(() => {
    if (requestId === '') return
    let current = true
    setLoad({ state: 'loading' })
    getConsentRequest(requestId)
      .then((request) => {
        if (current) setLoad({ state: 'ready', request })
      })
      .catch((err: unknown) => {
        if (!current) return
        if (err instanceof ApiError && err.code === 'request_expired') setLoad({ state: 'expired' })
        else if (err instanceof ApiError && err.code === 'assistants_off') setLoad({ state: 'off' })
        else setLoad({ state: 'failed', message: err instanceof ApiError && err.message ? err.message : null })
      })
    return () => {
      current = false
    }
  }, [requestId, version])

  if (load.state === 'ready') {
    return <ConsentForm requestId={requestId} request={load.request} onGone={setLoad} />
  }

  return (
    <AuthShell title={t('auth.consent.titleGeneric')}>
      {load.state === 'loading' && (
        <div role="status" className="flex flex-col gap-3">
          <span className="sr-only">{t('common.loading')}</span>
          <Skeleton className="h-4 w-2/3 rounded-md" />
          <Skeleton className="h-16 rounded-md" />
          <Skeleton className="h-9 rounded-md" />
        </div>
      )}
      {(load.state === 'expired' || load.state === 'off') && (
        <div className="flex flex-col gap-4">
          <Notice tone="neutral">{t(load.state === 'expired' ? 'auth.consent.expired' : 'auth.consent.off')}</Notice>
          <Link to="/" className={buttonVariants({ variant: 'outline', className: 'w-full' })}>
            {t('auth.consent.openMail')}
          </Link>
        </div>
      )}
      {load.state === 'failed' && (
        <Notice
          tone="danger"
          action={
            <Button type="button" variant="outline" size="sm" onClick={() => setVersion((v) => v + 1)}>
              {t('auth.session.retry')}
            </Button>
          }
        >
          {load.message ?? t('auth.consent.loadFailed')}
        </Notice>
      )}
    </AuthShell>
  )
}

function ConsentForm({
  requestId,
  request,
  onGone,
}: {
  requestId: string
  request: ConsentRequest
  onGone: (load: Load) => void
}) {
  const t = useT()
  const id = useId()
  const { client, accounts } = request
  const clientHost = siteHost(client.uri)
  // With one account there's nothing to choose.
  const [accountIds, setAccountIds] = useState<ReadonlySet<string>>(
    () => new Set(accounts.length === 1 ? [accounts[0].id] : []),
  )
  const [permission, setPermission] = useState<AssistantPermission>('read')
  const [error, setError] = useState<FieldError | null>(null)
  // Set from the click until the browser has left: the request can be answered only once.
  const [pending, setPending] = useState<'approve' | 'deny' | null>(null)

  function toggleAccount(accountId: string, on: boolean) {
    setAccountIds((prev) => {
      const next = new Set(prev)
      if (on) next.add(accountId)
      else next.delete(accountId)
      return next
    })
    if (on && error?.field === 'accounts') setError(null)
  }

  async function answer(kind: 'approve' | 'deny') {
    if (kind === 'approve' && accountIds.size === 0) {
      setError({ field: 'accounts', text: t('settings.assistants.error.accounts') })
      return
    }
    setError(null)
    setPending(kind)
    try {
      const reply: ConsentAnswer =
        kind === 'approve'
          ? await approveConsentRequest(requestId, { accountIds: [...accountIds], permission })
          : await denyConsentRequest(requestId)
      if (!isWebAddress(reply.redirect)) {
        setError({ field: 'form', text: t('auth.consent.failed') })
        setPending(null)
        return
      }
      window.location.assign(reply.redirect)
    } catch (err) {
      setPending(null)
      const code = err instanceof ApiError ? err.code : undefined
      if (code === 'request_expired') onGone({ state: 'expired' })
      else if (code === 'assistants_off') onGone({ state: 'off' })
      else if (code === 'invalid_accounts') setError({ field: 'accounts', text: t('settings.assistants.error.accounts') })
      else if (code === 'invalid_permission') setError({ field: 'permission', text: t('auth.consent.error.permission') })
      else setError({ field: 'form', text: err instanceof ApiError && err.message ? err.message : t('auth.consent.failed') })
    }
  }

  return (
    <AuthShell title={t('auth.consent.title', { name: client.name })} subtitle={clientHost ?? undefined}>
      <form
        className="flex flex-col gap-5"
        onSubmit={(event) => {
          event.preventDefault()
          void answer('approve')
        }}
      >
        <p className="text-sm break-all">{t('auth.consent.redirectHost', { host: client.redirectHost })}</p>

        <SignedInAs disabled={pending !== null} />

        {error?.field === 'form' && <Notice tone="danger">{error.text}</Notice>}

        <fieldset
          className="flex min-w-0 flex-col"
          disabled={pending !== null}
          aria-describedby={error?.field === 'accounts' ? `${id}-accounts-error` : undefined}
        >
          <legend className="mb-1.5 text-sm font-medium">{t('settings.assistants.accounts')}</legend>
          <ul className="flex flex-col">
            {accounts.map((account) => (
              <li key={account.id}>
                <Label className="min-h-8 cursor-pointer font-normal pointer-coarse:min-h-11">
                  <Checkbox
                    checked={accountIds.has(account.id)}
                    disabled={pending !== null}
                    aria-invalid={error?.field === 'accounts'}
                    onCheckedChange={(on) => toggleAccount(account.id, on)}
                  />
                  <span className="min-w-0 break-all">{account.address}</span>
                </Label>
              </li>
            ))}
          </ul>
          {error?.field === 'accounts' && (
            <p id={`${id}-accounts-error`} role="alert" className="mt-1.5 text-sm text-destructive">
              {error.text}
            </p>
          )}
        </fieldset>

        <div className="flex flex-col gap-1.5">
          <ChoiceGroup<AssistantPermission>
            label={t('settings.assistants.permission.label')}
            choices={[
              { value: 'read', label: t('settings.assistants.permission.read') },
              { value: 'draft', label: t('settings.assistants.permission.draft') },
            ]}
            value={permission}
            onChange={setPermission}
            disabled={pending !== null}
          />
          {error?.field === 'permission' && (
            <p role="alert" className="text-sm text-destructive">
              {error.text}
            </p>
          )}
        </div>

        <div className="flex flex-col-reverse gap-2 sm:flex-row">
          <Button
            type="button"
            variant="outline"
            className="sm:flex-1"
            disabled={pending !== null}
            onClick={() => void answer('deny')}
          >
            {pending === 'deny' ? t('auth.consent.denying') : t('auth.consent.deny')}
          </Button>
          <Button type="submit" className="sm:flex-1" disabled={pending !== null}>
            {pending === 'approve' ? t('auth.consent.approving') : t('auth.consent.approve')}
          </Button>
        </div>
        {/* A changed button label isn't announced, so the wait is said here too. */}
        <p role="status" aria-live="polite" className="sr-only">
          {pending === 'approve' ? t('auth.consent.approving') : pending === 'deny' ? t('auth.consent.denying') : ''}
        </p>
      </form>
    </AuthShell>
  )
}

/**
 * Who is about to give the assistant access, and a way to be someone else: signing out sends the
 * browser to sign-in, which comes back to this request afterwards.
 */
function SignedInAs({ disabled }: { disabled: boolean }) {
  const t = useT()
  const { setUnauthenticated } = useSession()
  const accounts = useAccounts()
  const [signingOut, setSigningOut] = useState(false)
  const primary = accounts.data?.find((account) => account.isPrimary) ?? accounts.data?.[0]
  const address = primary === undefined ? null : (primary.address ?? primary.imapUsername)

  async function switchUser() {
    setSigningOut(true)
    // First, while the session still lets the server drop this device; it never throws.
    await signOutDevice()
    try {
      await logout()
    } catch (err) {
      // Signed out here regardless; sign-in follows either way.
      console.warn('Sign-out request failed; signed out locally', err)
    } finally {
      setUnauthenticated()
    }
  }

  return (
    <p className="flex flex-wrap items-center gap-x-2 text-sm text-muted-foreground">
      {address !== null && <span className="min-w-0 break-all">{t('auth.consent.signedInAs', { address })}</span>}
      <Button
        type="button"
        variant="link"
        className="h-auto px-0"
        disabled={disabled || signingOut}
        onClick={() => void switchUser()}
      >
        {t('auth.consent.switchUser')}
      </Button>
    </p>
  )
}
