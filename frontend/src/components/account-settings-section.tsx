/**
 * `AccountSettingsSection` is the Accounts section of Settings (`settings-view.tsx`):
 * every account with its primary/active/needs-update badges, and Add account.
 * A row expands in place at `/settings/accounts/:accountId` (the sidebar's
 * account card links there, and the old `/accounts/:id` redirects there) to Switch to,
 * Change password, Connection details, Remove and the account's default signatures.
 *
 * Connection details only corrects what Imapio has saved for the account; it never touches the
 * mail server. Change password does, and only on the primary account, so it lives in Security.
 *
 * An account that signs in through Google or Microsoft has no password or connection details to
 * edit: those stay, disabled with the reason; when its grant was withdrawn it offers that
 * provider's sign-in again. A password account
 * whose address a configured provider handles offers moving to that provider's sign-in. Those
 * flows come back here as `?done=<intent>` or `?error=<code>`, told once as a bottom message.
 *
 * Removal: never for the primary account (the backend also refuses with
 * `primary_account_immutable`), and removing the active account switches to the
 * primary one. A failed removal goes to the bottom message.
 */
import { useContext, useEffect, useRef, useState } from 'react'
import { useNavigate, useParams, useSearchParams } from 'react-router'
import { ChevronDownIcon } from 'lucide-react'
import { AddAccountDialog } from '@/components/add-account-dialog'
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@imapio/ui/components/alert-dialog'
import { CredentialUpdateDialog } from '@/components/credential-update-dialog'
import { ProviderButton } from '@imapio/session/provider-buttons'
import { UnavailableIf } from '@imapio/ui/components/unavailable'
import { Button } from '@imapio/ui/components/button'
import { Label } from '@imapio/ui/components/label'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@imapio/ui/components/select'
import { Skeleton } from '@imapio/ui/components/skeleton'
import { useNotify } from '@imapio/ui/lib/notify'
import { PreferencesContext } from '@/context/preferences-context'
import { useAccounts } from '@/hooks/use-accounts'
import { useSession } from '@/hooks/use-session'
import { useSignatures } from '@/hooks/use-signatures'
import { useProviderMatch, useSignInProviders } from '@imapio/session/use-sign-in-providers'
import { addAccountReason } from '@/lib/external-accounts'
import { accountAddress } from '@/lib/account-address'
import { ApiError, getPasswordChangeSupport, removeAccount, setSignatureDefaults } from '@/lib/api'
import { dropAccount } from '@/lib/mail-cache/store'
import type { AccountListItem, AuthOptions, Signature, SignInProvider } from '@imapio/api/types'
import { accountProvider, managedAtText } from '@/lib/provider-features'
import { providerErrorText } from '@imapio/session/provider-sign-in'
import { cn } from '@imapio/ui/lib/utils'
import { useT, type Translate } from '@/i18n'

export function AccountSettingsSection() {
  const t = useT()
  const { accountId: expandedId = null } = useParams()
  const [addOpen, setAddOpen] = useState(false)
  const { data: accounts, loading, error, refetch } = useAccounts()
  const { activeAccountId, setActiveAccountId } = useSession()
  const { data: signatures } = useSignatures()
  const navigate = useNavigate()
  const [canChangePassword, setCanChangePassword] = useState<boolean | null>(null)
  const authOptions = useSignInProviders()
  useProviderReturn()

  useEffect(() => {
    let cancelled = false
    getPasswordChangeSupport()
      .then((supported) => {
        if (!cancelled) setCanChangePassword(supported)
      })
      .catch((err: unknown) => {
        // The button stays, disabled; the rest of the section still works.
        console.warn('Could not find out whether passwords can be changed', err)
        if (!cancelled) setCanChangePassword(false)
      })
    return () => {
      cancelled = true
    }
  }, [])

  /** Expands `id`'s row, or with `null` collapses it, in place of this entry. */
  function expand(id: string | null) {
    navigate(id === null ? '/settings/accounts' : `/settings/accounts/${encodeURIComponent(id)}`, { replace: true })
  }

  return (
    <div className="flex flex-col gap-4">
      <header>
        <h2 className="text-lg font-semibold">{t('settings.section.accounts')}</h2>
      </header>

      {loading && (
        <div className="flex max-w-lg flex-col gap-1" role="status">
          <span className="sr-only">{t('settings.accounts.loading')}</span>
          {Array.from({ length: 2 }).map((_, i) => (
            <Skeleton key={i} className="h-14 rounded-lg" />
          ))}
        </div>
      )}

      {error && (
        <div role="alert" className="rounded-lg bg-destructive/10 p-3 text-sm text-destructive">
          {error.message}
        </div>
      )}

      {accounts && (
        <ul className="flex max-w-lg flex-col gap-1">
          {accounts.map((account) => (
            <AccountRow
              key={account.id}
              account={account}
              accounts={accounts}
              signatures={signatures ?? []}
              authOptions={authOptions}
              isActive={activeAccountId === account.id}
              changePasswordReason={
                !account.isPrimary
                  ? t('settings.accounts.passwordOnlyPrimary')
                  : canChangePassword === false
                    ? t('settings.accounts.passwordUnsupported')
                    : null
              }
              onChangePassword={() => navigate('/settings/security')}
              expanded={expandedId === account.id}
              onToggle={() => expand(expandedId === account.id ? null : account.id)}
              onSwitch={() => setActiveAccountId(account.id)}
              onUpdated={refetch}
              onRemoved={(primaryId) => {
                if (activeAccountId === account.id) setActiveAccountId(primaryId)
                refetch()
                expand(null)
              }}
            />
          ))}
          {accounts.length === 0 && <li className="text-sm text-muted-foreground">{t('settings.accounts.none')}</li>}
        </ul>
      )}

      <Button type="button" variant="outline" onClick={() => setAddOpen(true)} className="self-start">
        {t('settings.accounts.add')}
      </Button>

      <AddAccountDialog
        open={addOpen}
        onOpenChange={setAddOpen}
        onAdded={(account) => {
          refetch()
          setActiveAccountId(account.id)
        }}
      />
    </div>
  )
}

/** Tells, once, how a provider flow started here came back (`?done=` / `?error=`), then drops it from the address. */
function useProviderReturn() {
  const t = useT()
  const notify = useNotify()
  const [searchParams, setSearchParams] = useSearchParams()
  const done = searchParams.get('done')
  const error = searchParams.get('error')
  // Strict mode runs the effect twice before the address changes; the message goes out once.
  const told = useRef<string | null>(null)

  useEffect(() => {
    if (done === null && error === null) return
    const key = `${done ?? ''}|${error ?? ''}`
    if (told.current !== key) {
      told.current = key
      if (error !== null) {
        const text = providerErrorText(error)
        if (text !== null) notify({ tone: 'danger', text })
      } else if (done === 'add') {
        notify({ tone: 'success', text: t('settings.accounts.done.add') })
      } else if (done === 'reauth') {
        notify({ tone: 'success', text: t('settings.accounts.done.reauth') })
      } else if (done === 'switch') {
        notify({ tone: 'success', text: t('settings.accounts.done.switch') })
      }
    }
    setSearchParams(
      (params) => {
        const next = new URLSearchParams(params)
        next.delete('done')
        next.delete('error')
        next.delete('signInAt')
        return next
      },
      { replace: true },
    )
  }, [done, error, notify, setSearchParams, t])
}

function signInLabel(provider: SignInProvider | null, t: Translate): string {
  if (provider === 'google') return t('settings.accounts.signIn.google')
  if (provider === 'microsoft') return t('settings.accounts.signIn.microsoft')
  return t('settings.accounts.signIn.password')
}

interface AccountRowProps {
  account: AccountListItem
  accounts: AccountListItem[]
  /** The person's signatures, for the defaults. */
  signatures: Signature[]
  /** The sign-in options here (null until known), for moving a password account to a provider. */
  authOptions: AuthOptions | null
  isActive: boolean
  /** Why Change password can't be used here, null when it can. */
  changePasswordReason: string | null
  onChangePassword: () => void
  expanded: boolean
  onToggle: () => void
  onSwitch: () => void
  onUpdated: () => void
  /** The account is gone; `primaryId` is the account to switch to if it was active. */
  onRemoved: (primaryId: string | null) => void
}

function AccountRow({ account, accounts, signatures, authOptions, isActive, changePasswordReason, onChangePassword, expanded, onToggle, onSwitch, onUpdated, onRemoved }: AccountRowProps) {
  const t = useT()
  const notify = useNotify()
  const preferences = useContext(PreferencesContext)
  const [removing, setRemoving] = useState(false)
  const [updateOpen, setUpdateOpen] = useState(false)
  const [confirmRemove, setConfirmRemove] = useState(false)
  const panelId = `account-${account.id}-actions`
  const provider = accountProvider(account)
  const address = accountAddress(account)
  // Only a password account can move, and only to the provider that handles its address.
  const switchTo = useProviderMatch(provider === null && expanded ? address : '', authOptions?.providers ?? null)
  // What a provider account can't change here: its provider manages it.
  const managed = provider === null ? undefined : managedAtText(provider, t)

  async function handleRemove() {
    const startedAt = Date.now()
    setRemoving(true)
    try {
      await removeAccount(account.id)
      void dropAccount(account.id)
      // Its folder order and notified folders go with it.
      preferences?.setFolderOrder(account.id, null)
      preferences?.setNotifyFolders(account.id, null)
      const primary = accounts.find((a) => a.isPrimary && a.id !== account.id)
      onRemoved(primary?.id ?? null)
    } catch (err) {
      notify({
        tone: 'danger',
        text: err instanceof ApiError && err.message ? err.message : t('settings.accounts.removeFailed'),
        startedAt,
      })
      setRemoving(false)
    }
  }

  return (
    <li className="rounded-lg border text-sm">
      <button
        type="button"
        onClick={onToggle}
        aria-expanded={expanded}
        aria-controls={panelId}
        className="flex w-full items-center gap-1.5 rounded-lg p-3 text-start hover:bg-muted/50"
      >
        <span className="flex min-w-0 flex-1 flex-wrap items-center gap-1.5">
          <span className="min-w-0 break-all">{address}</span>
          {account.isPrimary && (
            <span className="rounded bg-primary/10 px-1.5 py-0.5 text-xs text-brand-text">{t('settings.accounts.badge.primary')}</span>
          )}
          {isActive && <span className="rounded bg-muted-foreground/10 px-1.5 py-0.5 text-xs">{t('settings.accounts.badge.active')}</span>}
          {account.credentialStatus === 'needs_update' && (
            <span className="rounded bg-amber-500/10 px-1.5 py-0.5 text-xs whitespace-nowrap text-amber-700 dark:text-amber-400">
              {t('settings.accounts.badge.needsUpdate')}
            </span>
          )}
        </span>
        <ChevronDownIcon
          aria-hidden
          className={cn('size-4 shrink-0 text-muted-foreground transition-transform duration-(--motion-fast) ease-motion', expanded && 'rotate-180')}
        />
      </button>

      {expanded && (
        <div id={panelId} className="flex flex-wrap gap-2 border-t p-3">
          <p className="w-full text-xs text-muted-foreground">{signInLabel(provider, t)}</p>
          {!isActive && (
            <Button type="button" variant="outline" size="sm" onClick={onSwitch}>
              {t('settings.accounts.switchTo')}
            </Button>
          )}
          {provider !== null && account.credentialStatus === 'needs_update' && (
            <ProviderButton
              provider={provider}
              intent="reauth"
              account={account.id}
              email={address}
              size="sm"
              label={t('auth.provider.signInAgain')}
            />
          )}
          <UnavailableIf reason={managed}>
            <Button
              type="button"
              variant="outline"
              size="sm"
              disabled={managed === undefined && changePasswordReason !== null}
              onClick={onChangePassword}
            >
              {t('settings.accounts.changePassword')}
            </Button>
          </UnavailableIf>
          <UnavailableIf reason={managed}>
            <Button type="button" variant="outline" size="sm" onClick={() => setUpdateOpen(true)}>
              {t('settings.accounts.connectionDetails')}
            </Button>
          </UnavailableIf>
          {switchTo !== null && (
            <ProviderButton
              provider={switchTo.provider}
              intent="switch"
              account={account.id}
              email={address}
              size="sm"
              label={switchTo.provider === 'google' ? t('settings.accounts.useGoogle') : t('settings.accounts.useMicrosoft')}
              unavailableReason={authOptions === null ? t('auth.provider.notSetUp') : addAccountReason(switchTo.provider, authOptions)}
            />
          )}
          {!account.isPrimary && (
            <Button type="button" variant="destructive" size="sm" disabled={removing} onClick={() => setConfirmRemove(true)}>
              {removing ? t('settings.accounts.removing') : t('settings.accounts.remove')}
            </Button>
          )}
          {(managed ?? changePasswordReason) !== null && (
            <p className="w-full text-xs text-muted-foreground">{managed ?? changePasswordReason}</p>
          )}
          {signatures.length > 0 && (
            <fieldset className="mt-2 w-full">
              <legend className="mb-2 text-sm font-medium">{t('settings.accounts.signature.legend')}</legend>
              <div className="grid gap-3 sm:grid-cols-2">
                <SignatureDefault account={account} kind="new" signatures={signatures} onUpdated={onUpdated} />
                <SignatureDefault account={account} kind="reply" signatures={signatures} onUpdated={onUpdated} />
              </div>
            </fieldset>
          )}
        </div>
      )}

      <AlertDialog open={confirmRemove} onOpenChange={setConfirmRemove}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t('settings.accounts.removeTitle', { address })}</AlertDialogTitle>
            <AlertDialogDescription>{t('settings.accounts.removeDescription')}</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t('common.cancel')}</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              onClick={() => {
                setConfirmRemove(false)
                void handleRemove()
              }}
            >
              {t('settings.accounts.remove')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      <CredentialUpdateDialog
        open={updateOpen}
        onOpenChange={setUpdateOpen}
        accountId={account.id}
        imapUsername={account.imapUsername}
        onUpdated={onUpdated}
      />
    </li>
  )
}

/** Value of the None choice in the signature selects. */
const NO_SIGNATURE = 'none'

interface SignatureDefaultProps {
  account: AccountListItem
  kind: 'new' | 'reply'
  signatures: Signature[]
  onUpdated: () => void
}

/** The account's default signature for new messages or for replies and forwards. */
function SignatureDefault({ account, kind, signatures, onUpdated }: SignatureDefaultProps) {
  const t = useT()
  const notify = useNotify()
  const id = `account-${account.id}-signature-${kind}`
  const current = (kind === 'new' ? account.newSignatureId : account.replySignatureId) ?? null
  const [value, setValue] = useState(current)
  const name = (signatureId: string | null) =>
    signatures.find((signature) => signature.id === signatureId)?.name ?? t('settings.accounts.signature.none')

  async function choose(next: string | null) {
    const previous = value
    setValue(next)
    try {
      await setSignatureDefaults(account.id, {
        newSignatureId: kind === 'new' ? next : (account.newSignatureId ?? null),
        replySignatureId: kind === 'reply' ? next : (account.replySignatureId ?? null),
      })
      onUpdated()
    } catch (err) {
      console.warn('signature default not saved', err)
      setValue(previous)
      notify({ tone: 'danger', text: t('settings.accounts.signature.notSaved') })
    }
  }

  return (
    <div className="flex flex-col gap-1.5">
      <Label htmlFor={id}>{kind === 'new' ? t('settings.accounts.signature.newMessages') : t('settings.accounts.signature.replies')}</Label>
      <Select
        value={value ?? NO_SIGNATURE}
        onValueChange={(next) => {
          if (typeof next === 'string') void choose(next === NO_SIGNATURE ? null : next)
        }}
      >
        <SelectTrigger id={id} size="sm" className="w-full">
          <SelectValue>{() => name(value)}</SelectValue>
        </SelectTrigger>
        <SelectContent>
          <SelectItem value={NO_SIGNATURE}>{t('settings.accounts.signature.none')}</SelectItem>
          {signatures.map((signature) => (
            <SelectItem key={signature.id} value={signature.id}>
              {signature.name}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
    </div>
  )
}
