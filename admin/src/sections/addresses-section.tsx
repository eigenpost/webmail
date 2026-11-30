/**
 * The admin app's Addresses page, for the domain chosen in the top bar: extra addresses that deliver to
 * a mailbox and that its owner can send from, and aliases that deliver to several mailboxes, each
 * saying whether anyone may post to it or only its members. Both are made from the buttons in the
 * page's heading; removing an address and deleting an alias ask first.
 */
import { useCallback, useId, useState, type FormEvent } from 'react'
import { PlusIcon } from 'lucide-react'
import { addAlias, addMailboxAddress, deleteAlias, listAliases, listMailboxes, removeMailboxAddress, updateAlias } from '@imapio/api'
import type { AdminAlias, AdminMailbox } from '@imapio/api/types'
import { Button } from '@imapio/ui/components/button'
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@imapio/ui/components/dialog'
import { DropdownMenuItem, DropdownMenuSeparator } from '@imapio/ui/components/dropdown-menu'
import { Input } from '@imapio/ui/components/input'
import { Label } from '@imapio/ui/components/label'
import { Notice } from '@imapio/ui/components/notice'
import { Switch } from '@imapio/ui/components/switch'
import { Textarea } from '@imapio/ui/components/textarea'
import { UnavailableIf } from '@imapio/ui/components/unavailable'
import {
  AdminListSkeleton,
  AdminLoadError,
  CancelButton,
  ConfirmDialog,
  EmptyLine,
  Page,
  PageHeader,
  SearchableSelect,
  SectionHeading,
  StatusBadge,
  TypeToConfirmDialog,
} from '@/sections/admin-shared'
import { DataCell, DataRow, DataTable, Pager, RowMenu, SearchField } from '@/data-table'
import { matches, usePaged } from '@/list-state'
import { adminErrorText, isNoServer, useAdminLoad, type Loaded } from '@/use-admin'
import { useDomains, useScope } from '@/scope-state'
import { useOfflineReason } from '@/offline'
import { formatCount } from '@/format'
import { useT } from '@/i18n'

export function AddressesSection() {
  const t = useT()
  const domains = useDomains()
  const { domain } = useScope()
  const offlineReason = useOfflineReason()
  const loadMailboxes = useCallback(() => listMailboxes(domain ?? ''), [domain])
  const mailboxes = useAdminLoad(domain ? loadMailboxes : null)
  const loadAliases = useCallback(() => listAliases(domain ?? ''), [domain])
  const aliases = useAdminLoad(domain ? loadAliases : null)
  const [adding, setAdding] = useState(false)
  const [editing, setEditing] = useState<AdminAlias | 'new' | null>(null)
  const noServer = isNoServer(domains.error)

  return (
    <Page width="wide">
      <PageHeader title={t('admin.section.addresses')}>
        {domain !== null && !noServer && (
          <>
            <UnavailableIf reason={offlineReason ?? (mailboxes.data?.length === 0 ? t('admin.mailboxes.none') : undefined)}>
              <Button type="button" variant="outline" disabled={mailboxes.data === null} onClick={() => setAdding(true)}>
                <PlusIcon data-icon="inline-start" />
                {t('admin.extra.add')}
              </Button>
            </UnavailableIf>
            <UnavailableIf reason={offlineReason}>
              <Button type="button" onClick={() => setEditing('new')}>
                <PlusIcon data-icon="inline-start" />
                {t('admin.aliases.new')}
              </Button>
            </UnavailableIf>
          </>
        )}
      </PageHeader>

      {domains.error !== null && <AdminLoadError error={domains.error} fallback="admin.domains.loadFailed" onRetry={domains.reload} />}
      {domains.data !== null && domains.data.length === 0 && <EmptyLine>{t('admin.domains.none')}</EmptyLine>}

      {domain !== null && !noServer && (
        <>
          <ExtraAddresses mailboxes={mailboxes} />
          <Aliases aliases={aliases} onEdit={setEditing} />
          {mailboxes.data !== null && (
            <AddAddressDialog open={adding} domain={domain} mailboxes={mailboxes.data} onClose={() => setAdding(false)} onAdded={mailboxes.reload} />
          )}
          <AliasDialog domain={domain} alias={editing} onClose={() => setEditing(null)} onSaved={aliases.reload} />
        </>
      )}
    </Page>
  )
}

const EXTRA_COLUMNS = '@3xl:grid-cols-[minmax(0,1.5fr)_minmax(0,1.5fr)_2.25rem]'

function ExtraAddresses({ mailboxes }: { mailboxes: Loaded<AdminMailbox[]> }) {
  const t = useT()
  const [search, setSearch] = useState('')
  const [removing, setRemoving] = useState<{ address: string; mailbox: string } | null>(null)
  const extras = (mailboxes.data ?? []).flatMap((mailbox) => mailbox.addresses.map((address) => ({ address, mailbox: mailbox.address })))
  const rows = extras.filter((item) => matches(search, item.address, item.mailbox))
  const { page, pager } = usePaged(rows, search)

  return (
    <section className="flex flex-col gap-3" aria-labelledby="addresses-extra">
      <SectionHeading id="addresses-extra" title={t('admin.extra.title')} count={mailboxes.data !== null ? formatCount(extras.length) : undefined} />
      {mailboxes.error !== null && <AdminLoadError error={mailboxes.error} fallback="admin.mailboxes.loadFailed" onRetry={mailboxes.reload} />}
      {mailboxes.data === null && mailboxes.error === null && <AdminListSkeleton rows={2} />}
      {mailboxes.data !== null && extras.length === 0 && <EmptyLine>{t('admin.extra.none')}</EmptyLine>}
      {extras.length > 0 && (
        <>
          <SearchField label={t('admin.extra.search')} value={search} onChange={setSearch} />
          {rows.length === 0 ? (
            <EmptyLine>{t('admin.noMatch')}</EmptyLine>
          ) : (
            <DataTable
              label={t('admin.extra.title')}
              columns={EXTRA_COLUMNS}
              heads={[t('admin.address'), t('admin.extra.mailbox'), <span key="actions" className="sr-only">{t('admin.actions')}</span>]}
            >
              {page.map((item) => (
                <DataRow key={item.address} columns={EXTRA_COLUMNS}>
                  <DataCell kind="main">
                    <span className="font-medium break-all">{item.address}</span>
                  </DataCell>
                  <DataCell label={t('admin.extra.mailbox')}>
                    <span className="break-all text-muted-foreground">{item.mailbox}</span>
                  </DataCell>
                  <DataCell kind="actions">
                    <RowMenu label={t('admin.actionsFor', { name: item.address })}>
                      <DropdownMenuItem variant="destructive" onClick={() => setRemoving(item)}>
                        {t('admin.removeEllipsis')}
                      </DropdownMenuItem>
                    </RowMenu>
                  </DataCell>
                </DataRow>
              ))}
            </DataTable>
          )}
          <Pager state={pager} />
        </>
      )}
      <ConfirmDialog
        open={removing !== null}
        title={t('admin.extra.removeTitle', { address: removing?.address ?? '' })}
        body={t('admin.extra.removeWarning')}
        confirm={t('admin.remove')}
        failed="admin.extra.removeFailed"
        onConfirm={async () => {
          if (removing === null) return
          await removeMailboxAddress(removing.mailbox, removing.address)
          mailboxes.reload()
        }}
        onClose={() => setRemoving(null)}
      />
    </section>
  )
}

function AddAddressDialog({
  open,
  domain,
  mailboxes,
  onClose,
  onAdded,
}: {
  open: boolean
  domain: string
  mailboxes: AdminMailbox[]
  onClose: () => void
  onAdded: () => void
}) {
  const t = useT()
  const id = useId()
  const [picked, setPicked] = useState<string | null>(null)
  const [extra, setExtra] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const owner = mailboxes.some((mailbox) => mailbox.address === picked) ? picked : (mailboxes[0]?.address ?? null)

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const typed = extra.trim()
    if (owner === null || !typed) return
    const address = typed.includes('@') ? typed : `${typed}@${domain}`
    setBusy(true)
    setError(null)
    try {
      await addMailboxAddress(owner, address)
      setExtra('')
      onClose()
      onAdded()
    } catch (err) {
      setError(adminErrorText(err, 'admin.extra.addFailed'))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!next && !busy) {
          setError(null)
          onClose()
        }
      }}
    >
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>{t('admin.extra.newTitle')}</DialogTitle>
        </DialogHeader>
        <form id={`${id}-form`} className="flex flex-col gap-4" onSubmit={(event) => void handleSubmit(event)}>
          <div className="flex flex-col gap-1.5">
            <Label htmlFor={`${id}-address`}>{t('admin.address')}</Label>
            <Input
              id={`${id}-address`}
              required
              autoFocus
              autoComplete="off"
              spellCheck={false}
              placeholder={`hello@${domain}`}
              value={extra}
              disabled={busy}
              aria-invalid={error !== null}
              aria-describedby={error !== null ? `${id}-error` : undefined}
              onChange={(event) => setExtra(event.target.value)}
            />
            {error !== null && (
              <p id={`${id}-error`} role="alert" className="text-sm text-destructive">
                {error}
              </p>
            )}
          </div>
          <div className="flex flex-col gap-1.5">
            <Label htmlFor={`${id}-mailbox`}>{t('admin.extra.mailbox')}</Label>
            <SearchableSelect
              id={`${id}-mailbox`}
              choices={mailboxes.map((mailbox) => ({ value: mailbox.address, label: mailbox.address }))}
              value={owner}
              disabled={busy}
              searchLabel={t('admin.mailboxes.search')}
              noMatch={t('admin.noMatch')}
              onChange={setPicked}
            />
          </div>
        </form>
        <DialogFooter>
          <CancelButton disabled={busy} />
          <Button type="submit" form={`${id}-form`} disabled={busy}>
            {t('admin.extra.add')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

/** Members as typed: one per line, or split by commas or spaces. */
function parseMembers(text: string): string[] {
  return [...new Set(text.split(/[\s,;]+/).map((item) => item.trim()).filter(Boolean))]
}

const ALIAS_COLUMNS = '@3xl:grid-cols-[minmax(0,1.4fr)_minmax(0,2fr)_9rem_2.25rem]'

function Aliases({ aliases, onEdit }: { aliases: Loaded<AdminAlias[]>; onEdit: (alias: AdminAlias) => void }) {
  const t = useT()
  const [search, setSearch] = useState('')
  const [deleting, setDeleting] = useState<AdminAlias | null>(null)
  const rows = (aliases.data ?? []).filter((alias) => matches(search, alias.address, ...alias.members))
  const { page, pager } = usePaged(rows, search)

  return (
    <section className="mt-4 flex flex-col gap-3" aria-labelledby="addresses-aliases">
      <SectionHeading id="addresses-aliases" title={t('admin.aliases.title')} count={aliases.data !== null ? formatCount(aliases.data.length) : undefined} />
      {aliases.error !== null && <AdminLoadError error={aliases.error} fallback="admin.aliases.loadFailed" onRetry={aliases.reload} />}
      {aliases.data === null && aliases.error === null && <AdminListSkeleton rows={2} />}
      {aliases.data !== null && aliases.data.length === 0 && <EmptyLine>{t('admin.aliases.none')}</EmptyLine>}
      {aliases.data !== null && aliases.data.length > 0 && (
        <>
          <SearchField label={t('admin.aliases.search')} value={search} onChange={setSearch} />
          {rows.length === 0 ? (
            <EmptyLine>{t('admin.noMatch')}</EmptyLine>
          ) : (
            <DataTable
              label={t('admin.aliases.title')}
              columns={ALIAS_COLUMNS}
              heads={[t('admin.address'), t('admin.aliases.members'), t('admin.aliases.whoMayPost'), <span key="actions" className="sr-only">{t('admin.actions')}</span>]}
            >
              {page.map((alias) => (
                <DataRow key={alias.address} columns={ALIAS_COLUMNS}>
                  <DataCell kind="main">
                    <span className="font-medium break-all">{alias.address}</span>
                  </DataCell>
                  <DataCell label={t('admin.aliases.members')}>
                    <span className="break-all text-muted-foreground">{alias.members.join(', ')}</span>
                  </DataCell>
                  <DataCell label={t('admin.aliases.whoMayPost')}>
                    {alias.public ? (
                      <StatusBadge tone="neutral">{t('admin.aliases.anyone')}</StatusBadge>
                    ) : (
                      <StatusBadge tone="neutral">{t('admin.aliases.membersOnly')}</StatusBadge>
                    )}
                  </DataCell>
                  <DataCell kind="actions">
                    <RowMenu label={t('admin.actionsFor', { name: alias.address })}>
                      <DropdownMenuItem onClick={() => onEdit(alias)}>{t('admin.editEllipsis')}</DropdownMenuItem>
                      <DropdownMenuSeparator />
                      <DropdownMenuItem variant="destructive" onClick={() => setDeleting(alias)}>
                        {t('admin.deleteEllipsis')}
                      </DropdownMenuItem>
                    </RowMenu>
                  </DataCell>
                </DataRow>
              ))}
            </DataTable>
          )}
          <Pager state={pager} />
        </>
      )}
      <TypeToConfirmDialog
        open={deleting !== null}
        title={t('admin.deleteConfirm', { name: deleting?.address ?? '' })}
        body={t('admin.aliases.deleteWarning')}
        expected={deleting?.address ?? ''}
        typeLabel={t('admin.mailboxes.typeAddress')}
        confirm={t('admin.aliases.delete')}
        failed="admin.aliases.deleteFailed"
        onConfirm={async () => {
          if (deleting === null) return
          await deleteAlias(deleting.address)
          aliases.reload()
        }}
        onClose={() => setDeleting(null)}
      />
    </section>
  )
}

function AliasDialog({
  domain,
  alias,
  onClose,
  onSaved,
}: {
  domain: string
  alias: AdminAlias | 'new' | null
  onClose: () => void
  onSaved: () => void
}) {
  const t = useT()
  const id = useId()
  const [name, setName] = useState('')
  const [members, setMembers] = useState('')
  const [isPublic, setPublic] = useState(false)
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [kept, setKept] = useState(alias)
  if (alias !== null && alias !== kept) {
    setKept(alias)
    setName(alias === 'new' ? '' : alias.address)
    setMembers(alias === 'new' ? '' : alias.members.join('\n'))
    setPublic(alias === 'new' ? false : alias.public)
    setError(null)
  }
  const creating = kept === 'new'

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (alias === null) return
    const list = parseMembers(members)
    if (list.length === 0) {
      setError(t('admin.aliases.membersNeeded'))
      return
    }
    const trimmed = name.trim()
    const address = alias !== 'new' ? alias.address : trimmed.includes('@') ? trimmed : `${trimmed}@${domain}`
    const body: AdminAlias = { address, members: list, public: isPublic }
    setPending(true)
    setError(null)
    try {
      if (alias === 'new') await addAlias(body)
      else await updateAlias(body)
      onClose()
      onSaved()
    } catch (err) {
      setError(adminErrorText(err, 'admin.aliases.saveFailed'))
    } finally {
      setPending(false)
    }
  }

  return (
    <Dialog
      open={alias !== null}
      onOpenChange={(open) => {
        if (!open && !pending) onClose()
      }}
    >
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle className="break-all">{creating || kept === null ? t('admin.aliases.newTitle') : kept.address}</DialogTitle>
        </DialogHeader>
        {error && <Notice tone="danger">{error}</Notice>}
        <form id={`${id}-form`} className="flex flex-col gap-4" onSubmit={(event) => void handleSubmit(event)}>
          {creating && (
            <div className="flex flex-col gap-1.5">
              <Label htmlFor={`${id}-name`}>{t('admin.address')}</Label>
              <div className="flex flex-wrap items-center gap-x-1.5 gap-y-1">
                <Input
                  id={`${id}-name`}
                  required
                  autoFocus
                  autoComplete="off"
                  spellCheck={false}
                  className="min-w-32 flex-1"
                  value={name}
                  disabled={pending}
                  onChange={(event) => setName(event.target.value)}
                />
                <span className="text-sm break-all text-muted-foreground">@{domain}</span>
              </div>
            </div>
          )}
          <div className="flex flex-col gap-1.5">
            <Label htmlFor={`${id}-members`}>{t('admin.aliases.members')}</Label>
            <Textarea
              id={`${id}-members`}
              required
              autoFocus={!creating}
              spellCheck={false}
              rows={3}
              value={members}
              disabled={pending}
              onChange={(event) => setMembers(event.target.value)}
            />
          </div>
          <div className="flex items-center gap-2">
            <Switch id={`${id}-public`} checked={isPublic} disabled={pending} onCheckedChange={setPublic} />
            <Label htmlFor={`${id}-public`}>{t('admin.aliases.public')}</Label>
          </div>
        </form>
        <DialogFooter>
          <CancelButton disabled={pending} />
          <Button type="submit" form={`${id}-form`} disabled={pending}>
            {creating ? t('admin.aliases.create') : t('admin.save')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
