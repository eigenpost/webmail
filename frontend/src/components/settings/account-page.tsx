/**
 * One account in Settings. Its page is a summary: a row for each thing the account has, saying how it
 * is now (Auto-reply · Off, Filters · 3), each row opening that thing's own page; then its default
 * signatures, and what the account itself can do (switch to it, change its sign-in, its connection
 * details, remove it).
 *
 * Each state is asked of the account's server when the page opens. A server that can't be reached
 * says so on its rows; the rest of the page still works.
 */
import { Fragment, useContext, useEffect, useState, type ReactNode } from 'react'
import { Link, useNavigate } from 'react-router'
import { ArrowLeftIcon } from 'lucide-react'
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@eigenpost/ui/components/alert-dialog'
import { Button, buttonVariants } from '@eigenpost/ui/components/button'
import { Checkbox } from '@eigenpost/ui/components/checkbox'
import { Label } from '@eigenpost/ui/components/label'
import { Notice } from '@eigenpost/ui/components/notice'
import { Skeleton } from '@eigenpost/ui/components/skeleton'
import { UnavailableIf } from '@eigenpost/ui/components/unavailable'
import { useNotify } from '@eigenpost/ui/lib/notify'
import { ProviderButton } from '@eigenpost/session/provider-buttons'
import { useProviderMatch, useSignInProviders } from '@eigenpost/session/use-sign-in-providers'
import { formatCalendarDay } from '@eigenpost/i18n/format-date'
import type { AccountListItem, Folder, Signature } from '@eigenpost/api/types'
import { AutoReplySettingsSection } from '@/components/auto-reply-settings-section'
import { CredentialUpdateDialog } from '@/components/credential-update-dialog'
import { FilterSettingsSection } from '@/components/filter-settings-section'
import { FolderSettingsSection } from '@/components/folder-settings-section'
import { JunkSettingsSection } from '@/components/junk-settings-section'
import { StatusBadge } from '@eigenpost/ui/components/status-badge'
import { ChoiceRow, LinkRow, ROWS, SettingRow, SettingsGroup, SettingsPage } from '@/components/settings/rows'
import { PreferencesContext, usePreferences } from '@/context/preferences-context'
import { useOffline } from '@/context/connection-context'
import { useAutoReply } from '@/hooks/use-auto-reply'
import { useFilters } from '@/hooks/use-filters'
import { useFolders } from '@/hooks/use-folders'
import { useProviderReturn } from '@/hooks/use-provider-return'
import { useSession } from '@/hooks/use-session'
import { useSignatures } from '@/hooks/use-signatures'
import { accountAddress } from '@/lib/account-address'
import { ApiError, getJunkSettings, getPasswordStatus, removeAccount, setSignatureDefaults } from '@/lib/api'
import { addAccountReason } from '@/lib/external-accounts'
import { formatCount } from '@/lib/format-count'
import { folderDisplayName, folderRole, sortFolders } from '@/lib/folder-role'
import { dropAccount } from '@/lib/mail-cache/store'
import { offeredForNotifying, MAX_NOTIFY_FOLDERS, sameFolder } from '@/lib/notify-folders'
import { folderOrderOf, notifyFoldersOf, preferenceOf } from '@/lib/preferences'
import { accountProvider, featureOffText, managedAtText } from '@/lib/provider-features'
import { ACCOUNT_PAGE_LABEL, ACCOUNT_ROWS, accountPath, type AccountPageId } from '@/lib/settings-index'
import { getLanguage, useT, type Translate } from '@/i18n'
import { formatMessageDate } from '@eigenpost/i18n/format-date'
import { useClock } from '@/hooks/use-clock'

export interface AccountPageProps {
  account: AccountListItem
  accounts: AccountListItem[]
  /** The account list changed (a default signature, a fixed sign-in, a removal). */
  onChanged: () => void
}

export function AccountPage({ account, accounts, onChanged }: AccountPageProps) {
  const t = useT()
  const { activeAccountId, setActiveAccountId } = useSession()
  useProviderReturn()
  const address = accountAddress(account)
  const provider = accountProvider(account)
  // Until someone picks an account, the one they signed in with is the one in use, as in the mail.
  const inUse = (activeAccountId ?? accounts.find((entry) => entry.isPrimary)?.id ?? accounts[0]?.id) === account.id
  const [fixing, setFixing] = useState(false)

  return (
    <SettingsPage
      title={address}
      description={signInText(provider, t)}
      badge={inUse && <StatusBadge tone="neutral">{t('settings.accounts.inUse')}</StatusBadge>}
      actions={
        !inUse && (
          <Button type="button" variant="outline" onClick={() => setActiveAccountId(account.id)}>
            {t('settings.accounts.useAccount')}
          </Button>
        )
      }
    >
      {account.credentialStatus === 'needs_update' && (
        <Notice
          tone="warning"
          action={
            provider !== null ? (
              <ProviderButton
                provider={provider}
                intent="reauth"
                account={account.id}
                email={address}
                size="sm"
                label={t('auth.provider.signInAgain')}
              />
            ) : (
              <Button type="button" variant="outline" size="sm" onClick={() => setFixing(true)}>
                {t('settings.accounts.connectionDetails')}
              </Button>
            )
          }
        >
          {t('settings.accounts.needsUpdate')}
        </Notice>
      )}

      <MailGroup account={account} />

      <SignatureGroup account={account} onChanged={onChanged} />

      <ThisAccountGroup account={account} accounts={accounts} onChanged={onChanged} />

      <CredentialUpdateDialog
        open={fixing}
        onOpenChange={setFixing}
        accountId={account.id}
        imapUsername={account.imapUsername}
        onUpdated={onChanged}
      />
    </SettingsPage>
  )
}

function signInText(provider: ReturnType<typeof accountProvider>, t: Translate): string {
  if (provider === 'google') return t('settings.accounts.signsInWith.google')
  if (provider === 'microsoft') return t('settings.accounts.signsInWith.microsoft')
  return t('settings.accounts.signsInWith.password')
}

/** A row whose state is still being asked for. */
function Loading() {
  return <Skeleton className="inline-block h-4 w-14 align-middle" />
}

/** A row for something the account can't have here: its state is the reason, and it opens nothing. */
function OffRow({ anchor, label, reason }: { anchor?: string; label: string; reason: string }) {
  return <SettingRow anchor={anchor} label={<span className="text-muted-foreground">{label}</span>} description={reason} wrap={false} />
}

/** A row of the Mail group: either the row itself, or the reason the account can't have it here. */
type MailRow = { label: string; row: ReactNode } | { label: string; off: string }

/** What works comes first; what the server can't do follows as one line per reason ("Auto-reply,
 *  Filters and Junk · Not available on this server"), so an account on a plain server doesn't open on
 *  three grey rows, and nothing is hidden. The order of what works stays the same on every account. */
function MailGroup({ account }: { account: AccountListItem }) {
  const t = useT()
  const rows = [useAutoReplyRow(account), useFiltersRow(account), useJunkRow(account.id)]
  const offByReason = new Map<string, string[]>()
  for (const row of rows) if ('off' in row) offByReason.set(row.off, [...(offByReason.get(row.off) ?? []), row.label])
  return (
    <SettingsGroup title={t('settings.group.mail')}>
      {rows.map((row) => ('row' in row ? <Fragment key={row.label}>{row.row}</Fragment> : null))}
      <FoldersRow accountId={account.id} />
      <NotifyRow accountId={account.id} />
      {[...offByReason].map(([reason, labels]) => (
        <OffRow key={reason} label={joinLabels(labels)} reason={reason} />
      ))}
    </SettingsGroup>
  )
}

/** "Auto-reply, Filters and Junk", the way the active language writes a list. */
function joinLabels(labels: string[]): string {
  return new Intl.ListFormat(getLanguage(), { style: 'long', type: 'conjunction' }).format(labels)
}

function useAutoReplyRow(account: AccountListItem): MailRow {
  const t = useT()
  const label = t(ACCOUNT_PAGE_LABEL['auto-reply'])
  const offReason = featureOffText(account, 'autoReply', t)
  const { data, error } = useAutoReply(offReason === null ? account.id : '')
  const offline = useOffline()
  if (offReason !== null) return { label, off: offReason }
  if (data !== null && !data.available) return { label, off: t('settings.notOnServer') }
  const value =
    error !== null ? (
      t('settings.accounts.unreachable')
    ) : data === null ? (
      offline ? null : <Loading />
    ) : !data.on ? (
      t('settings.choice.off')
    ) : data.ended && data.end ? (
      t('settings.autoReply.endedOn', { date: formatCalendarDay(data.end) })
    ) : data.scheduled && data.start ? (
      t('settings.accounts.autoReplyFrom', { date: formatCalendarDay(data.start) })
    ) : (
      t('settings.choice.on')
    )
  return { label, row: <LinkRow to={accountPath(account.id, 'auto-reply')} label={label} value={value} problem={error !== null} /> }
}

function useFiltersRow(account: AccountListItem): MailRow {
  const t = useT()
  const label = t(ACCOUNT_PAGE_LABEL.filters)
  const offReason = featureOffText(account, 'filters', t)
  const filters = useFilters(offReason === null ? account.id : '')
  const offline = useOffline()
  if (offReason !== null) return { label, off: offReason }
  if (filters.status === 'not-configured' || filters.status === 'unsupported') return { label, off: t('settings.notOnServer') }
  const count = filters.data?.rules.length ?? 0
  const value =
    filters.status === 'error'
      ? t('settings.accounts.unreachable')
      : filters.status === 'loading'
        ? offline
          ? null
          : <Loading />
        : count === 0
          ? t('settings.accounts.filtersNone')
          : formatCount(count)
  return { label, row: <LinkRow to={accountPath(account.id, 'filters')} label={label} value={value} problem={filters.status === 'error'} /> }
}

type JunkState = { for: string; kind: 'filter'; label: string } | { for: string; kind: 'off' } | { for: string; kind: 'error' }

function useJunkRow(accountId: string): MailRow {
  const t = useT()
  const label = t(ACCOUNT_PAGE_LABEL.junk)
  const offline = useOffline()
  const [state, setState] = useState<JunkState | null>(null)

  useEffect(() => {
    if (offline) return
    let cancelled = false
    getJunkSettings(accountId)
      .then((settings) => {
        if (!cancelled) setState({ for: accountId, kind: 'filter', label: settings.filter })
      })
      .catch((err: unknown) => {
        if (cancelled) return
        if (err instanceof ApiError && err.code === 'needs_bundled_server') setState({ for: accountId, kind: 'off' })
        else {
          console.warn('Could not load the junk settings', err)
          setState({ for: accountId, kind: 'error' })
        }
      })
    return () => {
      cancelled = true
    }
  }, [accountId, offline])

  const current = state?.for === accountId ? state : null
  if (current?.kind === 'off') return { label, off: t('settings.notOnServer') }
  const value =
    current === null
      ? offline
        ? null
        : <Loading />
      : current.kind === 'error'
        ? t('settings.accounts.unreachable')
        : current.label === 'off'
          ? t('settings.junk.off')
          : current.label === 'strict'
            ? t('settings.junk.strict')
            : t('settings.junk.normal')
  return { label, row: <LinkRow to={accountPath(accountId, 'junk')} label={label} value={value} problem={current?.kind === 'error'} /> }
}

function FoldersRow({ accountId }: { accountId: string }) {
  const t = useT()
  const { data, error } = useFolders(accountId)
  const offline = useOffline()
  const value = data !== null ? formatCount(data.length) : error !== null ? t('settings.accounts.unreachable') : offline ? null : <Loading />
  return (
    <LinkRow
      to={accountPath(accountId, 'folders')}
      label={t(ACCOUNT_PAGE_LABEL.folders)}
      value={value}
      problem={data === null && error !== null}
    />
  )
}

function NotifyRow({ accountId }: { accountId: string }) {
  const t = useT()
  const { preferences } = usePreferences()
  const on = preferenceOf(preferences, 'notifications')
  const names = notifyFoldersOf(preferences, accountId)
  const value = !on
    ? t('settings.accounts.notificationsAreOff')
    : names.length === 1
      ? folderDisplayName(names[0], folderRole(names[0], []))
      : formatCount(names.length)
  return <LinkRow to={accountPath(accountId, 'notifications')} label={t(ACCOUNT_PAGE_LABEL.notifications)} value={value} />
}

/** Value of the None choice in the signature menus. */
const NO_SIGNATURE = 'none'

function SignatureGroup({ account, onChanged }: { account: AccountListItem; onChanged: () => void }) {
  const t = useT()
  const { data: signatures } = useSignatures()
  return (
    <SettingsGroup
      anchor="signature"
      title={t(ACCOUNT_ROWS.signature)}
      actions={
        <Link to="/settings/writing#setting-signatures" className={buttonVariants({ variant: 'ghost', size: 'sm', className: '-me-2 text-muted-foreground' })}>
          {t('settings.accounts.signature.edit')}
        </Link>
      }
    >
      <SignatureDefault account={account} kind="new" signatures={signatures} onChanged={onChanged} />
      <SignatureDefault account={account} kind="reply" signatures={signatures} onChanged={onChanged} />
    </SettingsGroup>
  )
}

/** The account's default signature for new messages, or for replies and forwards. */
function SignatureDefault({
  account,
  kind,
  signatures,
  onChanged,
}: {
  account: AccountListItem
  kind: 'new' | 'reply'
  /** `null` while they load. */
  signatures: Signature[] | null
  onChanged: () => void
}) {
  const t = useT()
  const notify = useNotify()
  const current = (kind === 'new' ? account.newSignatureId : account.replySignatureId) ?? null
  const [value, setValue] = useState(current)

  async function choose(next: string | null) {
    const previous = value
    setValue(next)
    try {
      await setSignatureDefaults(account.id, {
        newSignatureId: kind === 'new' ? next : (account.newSignatureId ?? null),
        replySignatureId: kind === 'reply' ? next : (account.replySignatureId ?? null),
      })
      onChanged()
    } catch (err) {
      console.warn('signature default not saved', err)
      setValue(previous)
      notify({ tone: 'danger', text: t('settings.accounts.signature.notSaved') })
    }
  }

  return (
    <ChoiceRow
      anchor={kind === 'new' ? 'signature' : undefined}
      label={kind === 'new' ? t('settings.accounts.signature.newMessages') : t('settings.accounts.signature.replies')}
      menu
      disabled={signatures === null}
      choices={[
        { value: NO_SIGNATURE, label: t('settings.accounts.signature.none') },
        ...(signatures ?? []).map((signature) => ({ value: signature.id, label: signature.name })),
      ]}
      value={value ?? NO_SIGNATURE}
      onChange={(next) => void choose(next === NO_SIGNATURE ? null : next)}
    />
  )
}

function ThisAccountGroup({ account, accounts, onChanged }: { account: AccountListItem; accounts: AccountListItem[]; onChanged: () => void }) {
  const t = useT()
  const notify = useNotify()
  const navigate = useNavigate()
  const preferences = useContext(PreferencesContext)
  const { activeAccountId, setActiveAccountId } = useSession()
  const authOptions = useSignInProviders()
  const [canChangePassword, setCanChangePassword] = useState<boolean | null>(null)
  // The row's state: when the password last changed through Eigenpost, null when there's no record.
  const [passwordChangedAt, setPasswordChangedAt] = useState<string | null>(null)
  const clock = useClock()
  const [editing, setEditing] = useState(false)
  const [confirmRemove, setConfirmRemove] = useState(false)
  const [removing, setRemoving] = useState(false)
  const provider = accountProvider(account)
  const address = accountAddress(account)
  // Only a password account can move, and only to the provider that handles its address.
  const switchTo = useProviderMatch(provider === null ? address : '', authOptions?.providers ?? null)
  // What a provider account can't change here: its provider manages it.
  const managed = provider === null ? undefined : managedAtText(provider, t)

  useEffect(() => {
    if (!account.isPrimary) return
    let cancelled = false
    getPasswordStatus()
      .then((status) => {
        if (cancelled) return
        setCanChangePassword(status.supported)
        setPasswordChangedAt(status.changedAt)
      })
      .catch((err: unknown) => {
        // The button stays, disabled; the rest of the page still works.
        console.warn('Could not find out whether passwords can be changed', err)
        if (!cancelled) setCanChangePassword(false)
      })
    return () => {
      cancelled = true
    }
  }, [account.isPrimary])

  const passwordReason =
    managed ??
    (!account.isPrimary
      ? t('settings.accounts.passwordOnlyPrimary')
      : canChangePassword === false
        ? t('settings.accounts.passwordUnsupported')
        : undefined)

  async function handleRemove() {
    const startedAt = Date.now()
    setRemoving(true)
    try {
      await removeAccount(account.id)
      void dropAccount(account.id)
      // Its folder order and notified folders go with it.
      preferences?.setFolderOrder(account.id, null)
      preferences?.setNotifyFolders(account.id, null)
      const primary = accounts.find((entry) => entry.isPrimary && entry.id !== account.id)
      if (activeAccountId === account.id && primary !== undefined) setActiveAccountId(primary.id)
      onChanged()
      void navigate(primary === undefined ? '/settings' : accountPath(primary.id), { replace: true })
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
    <SettingsGroup title={t('settings.accounts.thisAccount')}>
      {/* The password is changed on Security and devices; this row leads there like the rows above. */}
      {passwordReason !== undefined ? (
        <OffRow anchor="changePassword" label={t(ACCOUNT_ROWS.changePassword)} reason={passwordReason} />
      ) : canChangePassword === null ? (
        <SettingRow anchor="changePassword" label={t(ACCOUNT_ROWS.changePassword)}>
          <Loading />
        </SettingRow>
      ) : (
        <LinkRow
          anchor="changePassword"
          to="/settings/security#setting-password"
          label={t(ACCOUNT_ROWS.changePassword)}
          value={t('settings.security.password.lastChanged', {
            date: passwordChangedAt === null ? t('settings.security.password.never') : formatMessageDate(passwordChangedAt, undefined, undefined, clock),
          })}
        />
      )}
      {switchTo !== null && (
        <SettingRow label={t('settings.accounts.signInWith')}>
          <ProviderButton
            provider={switchTo.provider}
            intent="switch"
            account={account.id}
            email={address}
            size="sm"
            label={switchTo.provider === 'google' ? t('settings.accounts.useGoogle') : t('settings.accounts.useMicrosoft')}
            unavailableReason={authOptions === null ? t('auth.provider.notSetUp') : addAccountReason(switchTo.provider, authOptions)}
          />
        </SettingRow>
      )}
      <SettingRow anchor="connection" label={t(ACCOUNT_ROWS.connection)} description={managed}>
        <UnavailableIf reason={managed}>
          <Button type="button" variant="outline" size="sm" onClick={() => setEditing(true)}>
            {t('settings.accounts.edit')}
          </Button>
        </UnavailableIf>
      </SettingRow>
      <SettingRow
        anchor="remove"
        label={t(ACCOUNT_ROWS.remove)}
        description={account.isPrimary ? t('settings.accounts.removePrimary') : t('settings.accounts.removeDescription')}
      >
        <UnavailableIf reason={account.isPrimary ? t('settings.accounts.removePrimary') : undefined}>
          <Button type="button" variant="destructive" size="sm" disabled={removing} onClick={() => setConfirmRemove(true)}>
            {removing ? t('settings.accounts.removing') : t('settings.accounts.remove')}
          </Button>
        </UnavailableIf>
      </SettingRow>

      <AlertDialog open={confirmRemove} onOpenChange={setConfirmRemove}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle className="wrap-anywhere">{t('settings.accounts.removeTitle', { address })}</AlertDialogTitle>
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
        open={editing}
        onOpenChange={setEditing}
        accountId={account.id}
        imapUsername={account.imapUsername}
        onUpdated={onChanged}
      />
    </SettingsGroup>
  )
}

/** One of the account's own pages, with the way back to the account above its title. */
export function AccountSubPage({ account, page, backShown }: { account: AccountListItem; page: AccountPageId; backShown: boolean }) {
  const t = useT()
  const address = accountAddress(account)
  return (
    <div className="flex w-full max-w-2xl xl:max-w-[57.5rem] flex-col gap-2">
      {backShown && (
        <Link to={accountPath(account.id)} className={buttonVariants({ variant: 'ghost', size: 'sm', className: 'max-w-full gap-1 self-start px-2 text-muted-foreground' })}>
          <ArrowLeftIcon className="rtl:-scale-x-100" />
          <span className="truncate">{address}</span>
        </Link>
      )}
      {page === 'folders' ? (
        <FolderSettingsSection accountId={account.id} title={t(ACCOUNT_PAGE_LABEL[page])} description={backShown ? undefined : address} />
      ) : (
        <SettingsPage title={t(ACCOUNT_PAGE_LABEL[page])} description={backShown ? undefined : address}>
          {page === 'auto-reply' && <AutoReplySettingsSection account={account} />}
          {page === 'filters' && <FilterSettingsSection account={account} />}
          {page === 'junk' && <JunkSettingsSection accountId={account.id} />}
          {page === 'notifications' && <NotifyFoldersEditor account={account} />}
        </SettingsPage>
      )}
    </div>
  )
}

/** The account's folders whose new mail notifies. */
function NotifyFoldersEditor({ account }: { account: AccountListItem }) {
  const t = useT()
  const { preferences, setNotifyFolders } = usePreferences()
  const { data: folders, specialFolders, error, refetch } = useFolders(account.id)
  const on = preferenceOf(preferences, 'notifications')
  const notified = notifyFoldersOf(preferences, account.id)
  const rejects = specialFolders?.rejects ?? null
  const choices: Folder[] | null = folders
    ? sortFolders(
        folders.filter((folder) => offeredForNotifying(folder, rejects)),
        folderOrderOf(preferences, account.id),
      )
    : null
  const isNotified = (name: string) => notified.some((n) => sameFolder(n, name))
  const atLimit = choices !== null && choices.filter((f) => isNotified(f.name)).length >= MAX_NOTIFY_FOLDERS

  function toggle(name: string, checked: boolean) {
    if (choices === null) return
    // Built from the folders the server lists now, so a renamed or deleted one drops out.
    const next = choices.map((f) => f.name).filter((n) => (n === name ? checked : isNotified(n)))
    const inboxAlone = next.length === 1 && next[0].toUpperCase() === 'INBOX'
    setNotifyFolders(account.id, inboxAlone ? null : next)
  }

  return (
    <div className="flex flex-col gap-3">
      {!on && (
        <p className="text-sm text-muted-foreground">
          {t('settings.accounts.notificationsOff')}{' '}
          <Link to="/settings/notifications#setting-notifyNewMail" className="underline underline-offset-2 hover:text-foreground">
            {t('settings.section.notifications')}
          </Link>
        </p>
      )}
      {choices === null && !error && <Skeleton className="h-40 rounded-xl" />}
      {choices === null && error && (
        <div role="alert" className="flex flex-wrap items-center gap-2 text-sm text-destructive">
          <span>{t('settings.notifications.foldersLoadFailed')}</span>
          <Button type="button" variant="outline" size="xs" onClick={refetch}>
            {t('settings.shared.retry')}
          </Button>
        </div>
      )}
      {choices !== null && (
        <ul aria-label={t(ACCOUNT_PAGE_LABEL.notifications)} className={ROWS}>
          {choices.map((folder) => {
            const checked = isNotified(folder.name)
            return (
              <li key={folder.name}>
                <Label className="min-h-14 cursor-pointer px-4 py-3 font-normal" title={folder.name}>
                  <Checkbox checked={checked} disabled={!on || (!checked && atLimit)} onCheckedChange={(next) => toggle(folder.name, next)} />
                  <span className="min-w-0 truncate">{folderDisplayName(folder.name, folderRole(folder.name, folder.attributes))}</span>
                </Label>
              </li>
            )
          })}
        </ul>
      )}
    </div>
  )
}
