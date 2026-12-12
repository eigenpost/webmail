/**
 * Settings → Assistants: the connections that let an AI assistant read the person's mail and,
 * with Read and draft, write drafts. Each connection's secret shows once, when it's added;
 * Eigenpost keeps only its hash, so it can't be shown again.
 */
import { useEffect, useId, useState, type FormEvent } from 'react'
import { CheckIcon, ChevronDownIcon, CopyIcon, PencilIcon, ShieldOffIcon, Trash2Icon } from 'lucide-react'
import { ActionMenu } from '@/components/action-menu'
import { ChoiceGroup } from '@/components/preference-choice-group'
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
import { Button } from '@eigenpost/ui/components/button'
import { Checkbox } from '@eigenpost/ui/components/checkbox'
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@eigenpost/ui/components/dialog'
import { Input } from '@eigenpost/ui/components/input'
import { Label } from '@eigenpost/ui/components/label'
import { Notice } from '@eigenpost/ui/components/notice'
import { Skeleton } from '@eigenpost/ui/components/skeleton'
import { UnavailableIf } from '@eigenpost/ui/components/unavailable'
import { useOfflineReason } from '@/context/connection-context'
import { useNotify } from '@eigenpost/ui/lib/notify'
import { useAccounts } from '@/hooks/use-accounts'
import type { UseAssistantsResult } from '@/hooks/use-assistants'
import { useClock } from '@/hooks/use-clock'
import { useCopyText } from '@eigenpost/ui/hooks/use-copy-text'
import {
  ApiError,
  createAssistant,
  deleteAssistant,
  listAssistantActivity,
  revokeAssistant,
  updateAssistant,
} from '@/lib/api'
import type {
  AccountListItem,
  AssistantActivityEntry,
  AssistantConnection,
  AssistantPermission,
} from '@eigenpost/api/types'
import { formatFullDate, formatMessageDate } from '@eigenpost/i18n/format-date'
import { t as translate, useT, type TranslationKey } from '@/i18n'
import { cn } from '@eigenpost/ui/lib/utils'
import { EmptyState, ROW, ROWS, SettingsPage } from '@/components/settings/rows'

const NAME_MAX = 80

/** The quiet tag beside a name, the same look as the draft marker in the list. */
const TAG = 'rounded bg-muted px-1.5 py-0.5 text-xs font-medium text-muted-foreground'

const permissionLabel: Record<AssistantPermission, TranslationKey> = {
  read: 'settings.assistants.permission.read',
  draft: 'settings.assistants.permission.draft',
}

const toolLabel: Partial<Record<string, TranslationKey>> = {
  list_accounts: 'settings.assistants.tool.listAccounts',
  list_folders: 'settings.assistants.tool.listFolders',
  search_messages: 'settings.assistants.tool.search',
  read_message: 'settings.assistants.tool.readMessage',
  read_conversation: 'settings.assistants.tool.readConversation',
  create_draft: 'settings.assistants.tool.createDraft',
  update_draft: 'settings.assistants.tool.updateDraft',
}

const reasonLabel: Partial<Record<string, TranslationKey>> = {
  rate: 'settings.assistants.reason.rate',
  account: 'settings.assistants.reason.account',
  permission: 'settings.assistants.reason.permission',
  off: 'settings.assistants.reason.off',
  revoked: 'settings.assistants.reason.revoked',
  unreachable: 'settings.assistants.reason.unreachable',
  credentials: 'settings.assistants.reason.credentials',
  not_own: 'settings.assistants.reason.notOwn',
  not_found: 'settings.assistants.reason.notFound',
  too_large: 'settings.assistants.reason.tooLarge',
}

function errorText(err: unknown): string {
  return err instanceof ApiError && err.message ? err.message : translate('settings.shared.somethingWrong')
}

function accountAddress(account: AccountListItem): string {
  return account.address ?? account.imapUsername
}

export function AssistantsSettingsSection({ assistants }: { assistants: UseAssistantsResult }) {
  const t = useT()
  const { data, error, refetch, replace, remove } = assistants
  // `null` closed; `'new'` adding; a connection when editing it.
  const [editing, setEditing] = useState<AssistantConnection | 'new' | null>(null)
  const [revoking, setRevoking] = useState<AssistantConnection | null>(null)
  const [deleting, setDeleting] = useState<AssistantConnection | null>(null)
  const [activityOpen, setActivityOpen] = useState<ReadonlySet<string>>(() => new Set())
  const notify = useNotify()
  const clock = useClock()

  function toggleActivity(id: string) {
    setActivityOpen((prev) => {
      const next = new Set(prev)
      if (next.has(id)) next.delete(id)
      else next.add(id)
      return next
    })
  }

  async function handleRevoke() {
    const connection = revoking
    setRevoking(null)
    if (connection === null) return
    const startedAt = Date.now()
    try {
      replace(await revokeAssistant(connection.id))
    } catch (err) {
      notify({ tone: 'danger', text: errorText(err), startedAt })
    }
  }

  async function handleDelete() {
    const connection = deleting
    setDeleting(null)
    if (connection === null) return
    const startedAt = Date.now()
    try {
      await deleteAssistant(connection.id)
      remove(connection.id)
    } catch (err) {
      notify({ tone: 'danger', text: errorText(err), startedAt })
    }
  }

  const addButton = (
    <Button type="button" variant="outline" size="sm" onClick={() => setEditing('new')}>
      {t('settings.assistants.add')}
    </Button>
  )

  return (
    <SettingsPage
      title={t('settings.section.assistants')}
      actions={data !== null && data.connections.length > 0 && addButton}
    >
      {data === null && error === null && (
        <div className={ROWS} role="status">
          <span className="sr-only">{t('settings.assistants.loading')}</span>
          {Array.from({ length: 2 }).map((_, i) => (
            <div key={i} className={ROW}>
              <Skeleton className="h-12 w-full" />
            </div>
          ))}
        </div>
      )}

      {data === null && error !== null && (
        <Notice
          tone="danger"
          action={
            <Button type="button" variant="outline" size="sm" onClick={refetch}>
              {t('settings.shared.retry')}
            </Button>
          }
        >
          {t('settings.assistants.loadFailed')}
        </Notice>
      )}

      {data !== null && data.connections.length === 0 && (
        <div className={ROWS}>
          <EmptyState text={t('settings.assistants.noneYet')} action={addButton} />
        </div>
      )}

      {data !== null && data.connections.length > 0 && (
        <ul aria-label={t('settings.section.assistants')} className={ROWS}>
          {data.connections.map((connection) => {
            const revoked = connection.revokedAt !== null
            const open = activityOpen.has(connection.id)
            const activityId = `assistant-activity-${connection.id}`
            return (
              <ActionMenu
                key={connection.id}
                groups={[
                  [{ id: 'edit', label: t('settings.assistants.edit'), icon: <PencilIcon />, run: () => setEditing(connection) }],
                  // A live connection is revoked first, so a mistaken Delete can't also wipe its activity.
                  [
                    revoked
                      ? {
                          id: 'delete',
                          label: t('settings.shared.deleteEllipsis'),
                          icon: <Trash2Icon />,
                          destructive: true,
                          run: () => setDeleting(connection),
                        }
                      : {
                          id: 'revoke',
                          label: t('settings.assistants.revoke'),
                          icon: <ShieldOffIcon />,
                          destructive: true,
                          run: () => setRevoking(connection),
                        },
                  ],
                ]}
              >
                <li className={cn(ROW, 'flex flex-col gap-3')}>
                  <div className="flex flex-wrap items-center justify-between gap-x-6 gap-y-2.5">
                    <div className="flex min-w-0 flex-[1_1_12rem] flex-col gap-0.5">
                      <span className="flex flex-wrap items-center gap-2 text-sm font-medium">
                        <span className={cn('min-w-0 wrap-anywhere', revoked && 'text-muted-foreground')}>{connection.name}</span>
                        {connection.origin === 'sign_in' && <span className={TAG}>{t('settings.assistants.origin.signIn')}</span>}
                        {revoked && <span className={TAG}>{t('settings.assistants.revoked')}</span>}
                      </span>
                      <span className="text-xs wrap-anywhere text-muted-foreground">
                        {connection.accounts.map((account) => account.address).join(', ') || t('settings.assistants.noAccounts')}
                      </span>
                      <span className="text-xs text-muted-foreground">
                        {t(permissionLabel[connection.permission])} ·{' '}
                        {connection.lastUsedAt === null
                          ? t('settings.assistants.neverUsed')
                          : t('settings.assistants.lastUsed', {
                              date: formatMessageDate(connection.lastUsedAt, new Date(), undefined, clock),
                            })}
                      </span>
                    </div>
                    <div className="flex shrink-0 flex-wrap gap-2">
                      <Button
                        type="button"
                        variant="ghost"
                        size="sm"
                        aria-expanded={open}
                        aria-controls={open ? activityId : undefined}
                        onClick={() => toggleActivity(connection.id)}
                      >
                        {t('settings.assistants.activity')}
                        <ChevronDownIcon
                          data-icon="inline-end"
                          aria-hidden="true"
                          className={cn('transition-transform duration-(--motion-fast) ease-motion', open && 'rotate-180')}
                        />
                      </Button>
                      <Button type="button" variant="ghost" size="sm" onClick={() => setEditing(connection)}>
                        {t('settings.assistants.edit')}
                      </Button>
                    </div>
                  </div>
                  {open && (
                    <ActivityList id={activityId} connectionId={connection.id} showAccount={connection.accounts.length > 1} />
                  )}
                </li>
              </ActionMenu>
            )
          })}
        </ul>
      )}

      {data !== null && (
        <AssistantDialog
          editing={editing}
          address={data.address}
          onClose={() => setEditing(null)}
          onSaved={replace}
          // The confirmation replaces the dialog rather than stacking on it.
          onRevoke={(connection) => {
            setEditing(null)
            setRevoking(connection)
          }}
          onDelete={(connection) => {
            setEditing(null)
            setDeleting(connection)
          }}
        />
      )}

      <AlertDialog
        open={revoking !== null}
        onOpenChange={(open) => {
          if (!open) setRevoking(null)
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle className="break-words">
              {t('settings.assistants.revokeConfirm', { name: revoking?.name ?? '' })}
            </AlertDialogTitle>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t('common.cancel')}</AlertDialogCancel>
            <AlertDialogAction variant="destructive" onClick={() => void handleRevoke()}>
              {t('settings.assistants.revokeAction')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      <AlertDialog
        open={deleting !== null}
        onOpenChange={(open) => {
          if (!open) setDeleting(null)
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle className="break-words">
              {t('settings.shared.deleteConfirm', { name: deleting?.name ?? '' })}
            </AlertDialogTitle>
            <AlertDialogDescription>{t('settings.assistants.deleteDescription')}</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t('common.cancel')}</AlertDialogCancel>
            <AlertDialogAction variant="destructive" onClick={() => void handleDelete()}>
              {t('common.delete')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </SettingsPage>
  )
}

type FieldError = { field: 'name' | 'accounts' | 'form'; text: string }

function fieldError(err: unknown): FieldError {
  if (err instanceof ApiError) {
    if (err.code === 'invalid_name') return { field: 'name', text: translate('settings.assistants.error.name') }
    if (err.code === 'invalid_accounts') return { field: 'accounts', text: translate('settings.assistants.error.accounts') }
    if (err.code === 'revoked') return { field: 'form', text: translate('settings.assistants.error.revoked') }
  }
  return { field: 'form', text: errorText(err) }
}

/** Add or edit a connection; after an add, the same dialog shows the secret once. */
function AssistantDialog({
  editing,
  address,
  onClose,
  onSaved,
  onRevoke,
  onDelete,
}: {
  editing: AssistantConnection | 'new' | null
  address: string
  onClose: () => void
  onSaved: (connection: AssistantConnection) => void
  onRevoke: (connection: AssistantConnection) => void
  onDelete: (connection: AssistantConnection) => void
}) {
  const t = useT()
  const id = useId()
  const offlineReason = useOfflineReason()
  const accounts = useAccounts()
  const connection = editing === 'new' ? null : editing
  const revoked = connection !== null && connection.revokedAt !== null
  const [name, setName] = useState('')
  const [permission, setPermission] = useState<AssistantPermission>('read')
  const [accountIds, setAccountIds] = useState<ReadonlySet<string>>(() => new Set())
  const [error, setError] = useState<FieldError | null>(null)
  const [pending, setPending] = useState(false)
  // Held only while the dialog is open; closing it drops the secret for good.
  const [secret, setSecret] = useState<string | null>(null)
  const [copied, setCopied] = useState(false)
  const [confirmingClose, setConfirmingClose] = useState(false)

  useEffect(() => {
    setName(connection?.name ?? '')
    setPermission(connection?.permission ?? 'read')
    setAccountIds(new Set(connection?.accounts.map((account) => account.id) ?? []))
    setError(null)
    setSecret(null)
    setCopied(false)
    setConfirmingClose(false)
  }, [editing, connection])

  // With one account there's nothing to choose, so a new connection starts with it.
  const accountList = accounts.data ?? []
  const onlyAccount = editing === 'new' && accountList.length === 1 ? accountList[0].id : null
  useEffect(() => {
    if (onlyAccount !== null) setAccountIds(new Set([onlyAccount]))
  }, [onlyAccount])

  function toggleAccount(accountId: string, on: boolean) {
    setAccountIds((prev) => {
      const next = new Set(prev)
      if (on) next.add(accountId)
      else next.delete(accountId)
      return next
    })
    if (on && error?.field === 'accounts') setError(null)
  }

  // An uncopied secret is lost on close, so closing asks first.
  function requestClose() {
    if (secret !== null && !copied) setConfirmingClose(true)
    else onClose()
  }

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const trimmed = name.trim()
    if (trimmed.length === 0 || trimmed.length > NAME_MAX) {
      setError({ field: 'name', text: t('settings.assistants.error.name') })
      return
    }
    if (!revoked && accountIds.size === 0) {
      setError({ field: 'accounts', text: t('settings.assistants.error.accounts') })
      return
    }
    setError(null)
    setPending(true)
    try {
      if (connection === null) {
        const created = await createAssistant({ name: trimmed, permission, accountIds: [...accountIds] })
        onSaved(created.connection)
        setSecret(created.secret)
      } else {
        const patch: { name?: string; permission?: AssistantPermission; accountIds?: string[] } = {}
        if (trimmed !== connection.name) patch.name = trimmed
        if (!revoked) {
          if (permission !== connection.permission) patch.permission = permission
          const before = connection.accounts.map((account) => account.id)
          if (before.length !== accountIds.size || before.some((accountId) => !accountIds.has(accountId))) {
            patch.accountIds = [...accountIds]
          }
        }
        if (Object.keys(patch).length > 0) onSaved(await updateAssistant(connection.id, patch))
        onClose()
      }
    } catch (err) {
      setError(fieldError(err))
    } finally {
      setPending(false)
    }
  }

  const title =
    secret !== null
      ? t('settings.assistants.addedTitle')
      : connection === null
        ? t('settings.assistants.addTitle')
        : t('settings.assistants.editTitle')

  return (
    <Dialog
      open={editing !== null}
      // A stray click beside the secret would lose it for good; Done, Esc and the close button still close.
      disablePointerDismissal={secret !== null}
      onOpenChange={(open) => {
        if (!open) requestClose()
      }}
    >
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{title}</DialogTitle>
        </DialogHeader>
        {secret !== null ? (
          <>
            <SecretStep secret={secret} address={address} copied={copied} onCopied={() => setCopied(true)} onDone={requestClose} />
            <AlertDialog open={confirmingClose} onOpenChange={setConfirmingClose}>
              <AlertDialogContent>
                <AlertDialogHeader>
                  <AlertDialogTitle>{t('settings.assistants.closeUncopied')}</AlertDialogTitle>
                </AlertDialogHeader>
                <AlertDialogFooter>
                  <AlertDialogCancel>{t('common.cancel')}</AlertDialogCancel>
                  <AlertDialogAction variant="destructive" onClick={onClose}>
                    {t('settings.assistants.closeUncopiedAction')}
                  </AlertDialogAction>
                </AlertDialogFooter>
              </AlertDialogContent>
            </AlertDialog>
          </>
        ) : (
          <>
            {error?.field === 'form' && <Notice tone="danger">{error.text}</Notice>}
            <form id={`${id}-form`} className="flex flex-col gap-4" onSubmit={(event) => void handleSubmit(event)}>
              <div className="flex flex-col gap-1.5">
                <Label htmlFor={`${id}-name`}>{t('settings.assistants.name')}</Label>
                <Input
                  id={`${id}-name`}
                  required
                  autoComplete="off"
                  maxLength={NAME_MAX}
                  value={name}
                  aria-invalid={error?.field === 'name'}
                  aria-describedby={error?.field === 'name' ? `${id}-name-error` : undefined}
                  onChange={(event) => setName(event.target.value)}
                />
                {error?.field === 'name' && (
                  <p id={`${id}-name-error`} role="alert" className="text-sm text-destructive">
                    {error.text}
                  </p>
                )}
              </div>
              {!revoked && (
                <>
                  <fieldset
                    className="flex min-w-0 flex-col gap-1.5"
                    aria-describedby={error?.field === 'accounts' ? `${id}-accounts-error` : undefined}
                  >
                    <legend className="mb-1.5 text-sm font-medium">{t('settings.assistants.accounts')}</legend>
                    {accounts.data === null && accounts.error === null && <Skeleton className="h-8 rounded-md" />}
                    {accounts.data === null && accounts.error !== null && (
                      <Notice tone="danger">{errorText(accounts.error)}</Notice>
                    )}
                    {accountList.length > 0 && (
                      <ul className="flex flex-col">
                        {accountList.map((account) => (
                          <li key={account.id}>
                            <Label className="min-h-8 cursor-pointer font-normal pointer-coarse:min-h-11">
                              <Checkbox
                                checked={accountIds.has(account.id)}
                                aria-invalid={error?.field === 'accounts'}
                                onCheckedChange={(on) => toggleAccount(account.id, on)}
                              />
                              <span className="min-w-0 break-all">{accountAddress(account)}</span>
                            </Label>
                          </li>
                        ))}
                      </ul>
                    )}
                    {error?.field === 'accounts' && (
                      <p id={`${id}-accounts-error`} role="alert" className="text-sm text-destructive">
                        {error.text}
                      </p>
                    )}
                  </fieldset>
                  <ChoiceGroup<AssistantPermission>
                    label={t('settings.assistants.permission.label')}
                    choices={[
                      { value: 'read', label: t(permissionLabel.read) },
                      { value: 'draft', label: t(permissionLabel.draft) },
                    ]}
                    value={permission}
                    onChange={setPermission}
                  />
                </>
              )}
            </form>
            <DialogFooter>
              {connection !== null && (
                <span className="flex gap-2 sm:me-auto">
                  {/* Live: Revoke only. Delete comes once it's revoked. */}
                  <UnavailableIf reason={offlineReason}>
                    <Button
                      type="button"
                      variant="ghost"
                      className="text-destructive hover:bg-destructive/10 hover:text-destructive"
                      disabled={pending}
                      focusableWhenDisabled
                      onClick={() => (revoked ? onDelete(connection) : onRevoke(connection))}
                    >
                      {revoked ? t('settings.shared.deleteEllipsis') : t('settings.assistants.revoke')}
                    </Button>
                  </UnavailableIf>
                </span>
              )}
              <Button type="button" variant="outline" onClick={onClose}>
                {t('common.cancel')}
              </Button>
              <UnavailableIf reason={offlineReason}>
                <Button type="submit" form={`${id}-form`} disabled={pending} focusableWhenDisabled>
                  {pending
                    ? t('settings.shared.saving')
                    : connection === null
                      ? t('settings.assistants.create')
                      : t('common.save')}
                </Button>
              </UnavailableIf>
            </DialogFooter>
          </>
        )}
      </DialogContent>
    </Dialog>
  )
}

function SecretStep({
  secret,
  address,
  copied,
  onCopied,
  onDone,
}: {
  secret: string
  address: string
  copied: boolean
  onCopied: () => void
  onDone: () => void
}) {
  const t = useT()
  const id = useId()
  const copy = useCopyText()
  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-col gap-1.5">
        <Label htmlFor={`${id}-secret`}>{t('settings.assistants.secret')}</Label>
        <div className="flex gap-2">
          <Input
            id={`${id}-secret`}
            readOnly
            className="min-w-0 flex-1 font-mono"
            value={secret}
            onFocus={(event) => event.target.select()}
          />
          <Button
            type="button"
            variant="outline"
            onClick={() =>
              void copy(secret).then((done) => {
                if (done) onCopied()
              })
            }
          >
            {copied ? <CheckIcon /> : <CopyIcon />}
            {copied ? t('settings.assistants.copied') : t('settings.assistants.copySecret')}
          </Button>
        </div>
        <p className="text-sm text-muted-foreground">{t('settings.assistants.secretOnce')}</p>
      </div>
      <div className="flex flex-col gap-1.5">
        <Label htmlFor={`${id}-address`}>{t('settings.assistants.address')}</Label>
        <div className="flex gap-2">
          <Input
            id={`${id}-address`}
            readOnly
            className="min-w-0 flex-1"
            value={address}
            onFocus={(event) => event.target.select()}
          />
          <Button type="button" variant="outline" onClick={() => void copy(address)}>
            <CopyIcon />
            {t('settings.shared.copyAddress')}
          </Button>
        </div>
      </div>
      <Button type="button" className="w-full" onClick={onDone}>
        {t('settings.assistants.done')}
      </Button>
    </div>
  )
}

function entryResult(entry: AssistantActivityEntry): string {
  if (entry.outcome === 'ok') {
    if (entry.draftUid !== null) return translate('settings.assistants.draftWritten')
    if (entry.count !== null) return translate('common.messages', { count: entry.count })
    return translate('settings.assistants.outcome.ok')
  }
  const outcome = translate(entry.outcome === 'refused' ? 'settings.assistants.outcome.refused' : 'settings.assistants.outcome.failed')
  if (entry.reason === null) return outcome
  const reasonKey = reasonLabel[entry.reason]
  return translate('settings.assistants.outcomeWithReason', {
    outcome,
    reason: reasonKey === undefined ? entry.reason : translate(reasonKey),
  })
}

/** A connection's calls, newest first, a page at a time. */
function ActivityList({ id, connectionId, showAccount }: { id: string; connectionId: string; showAccount: boolean }) {
  const t = useT()
  const clock = useClock()
  const [entries, setEntries] = useState<AssistantActivityEntry[] | null>(null)
  const [next, setNext] = useState<number | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [loadingMore, setLoadingMore] = useState(false)
  const [version, setVersion] = useState(0)

  useEffect(() => {
    let current = true
    setError(null)
    listAssistantActivity(connectionId)
      .then((page) => {
        if (!current) return
        setEntries(page.entries)
        setNext(page.next)
      })
      .catch((err: unknown) => {
        if (current) setError(err instanceof ApiError && err.message ? err.message : translate('settings.assistants.activityLoadFailed'))
      })
    return () => {
      current = false
    }
  }, [connectionId, version])

  async function loadMore() {
    if (next === null) return
    setLoadingMore(true)
    setError(null)
    try {
      const page = await listAssistantActivity(connectionId, next)
      setEntries((prev) => [...(prev ?? []), ...page.entries])
      setNext(page.next)
    } catch (err) {
      setError(err instanceof ApiError && err.message ? err.message : translate('settings.assistants.activityLoadFailed'))
    } finally {
      setLoadingMore(false)
    }
  }

  return (
    <section id={id} aria-label={t('settings.assistants.activity')} className="flex flex-col gap-2 border-t pt-3">
      {entries === null && error === null && (
        <div role="status" className="flex flex-col gap-1">
          <span className="sr-only">{t('settings.assistants.activityLoading')}</span>
          <Skeleton className="h-10 w-full" />
          <Skeleton className="h-10 w-full" />
        </div>
      )}
      {entries !== null && entries.length === 0 && (
        <p className="text-sm text-muted-foreground">{t('settings.assistants.noActivity')}</p>
      )}
      {entries !== null && entries.length > 0 && (
        <ol className="flex flex-col divide-y text-sm">
          {entries.map((entry) => {
            const toolKey = toolLabel[entry.tool]
            // With one account every entry is on it; naming it each time is noise.
            const where = [showAccount ? entry.account?.address : null, entry.folder].filter((part) => part !== null && part !== undefined && part !== '')
            return (
              <li key={entry.id} className="flex flex-col gap-0.5 py-2 first:pt-0">
                <span className="flex flex-wrap items-baseline justify-between gap-x-3">
                  <span className="font-medium">{toolKey === undefined ? entry.tool : t(toolKey)}</span>
                  <time dateTime={entry.at} title={formatFullDate(entry.at, undefined, clock)} className="text-xs text-muted-foreground tabular-nums">
                    {formatMessageDate(entry.at, new Date(), undefined, clock)}
                  </time>
                </span>
                <span className={entry.outcome === 'ok' ? 'text-xs text-muted-foreground' : 'text-xs text-destructive'}>
                  {entryResult(entry)}
                </span>
                {where.length > 0 && <span className="text-xs wrap-anywhere text-muted-foreground">{where.join(' · ')}</span>}
              </li>
            )
          })}
        </ol>
      )}
      {error !== null && (
        <div role="alert" className="flex flex-wrap items-center gap-x-3 gap-y-2 text-sm text-destructive">
          <span className="min-w-0 flex-1">{error}</span>
          <Button
            type="button"
            variant="outline"
            size="sm"
            onClick={() => (entries === null ? setVersion((v) => v + 1) : void loadMore())}
          >
            {t('settings.shared.retry')}
          </Button>
        </div>
      )}
      {next !== null && error === null && (
        <Button type="button" variant="outline" size="sm" className="self-start" disabled={loadingMore} onClick={() => void loadMore()}>
          {t('settings.assistants.more')}
        </Button>
      )}
    </section>
  )
}
