/**
 * Settings → Addresses, administrators only, for one domain (`?domain=`): extra addresses that
 * deliver to a mailbox and that its owner can send from, and aliases that deliver to several
 * mailboxes, each saying whether anyone may post to it or only its members.
 */
import { useCallback, useId, useState, type FormEvent } from 'react'
import { PlusIcon } from 'lucide-react'
import { AdminHeader, AdminListSkeleton, AdminLoadError, DomainPicker } from '@/components/admin/admin-shared'
import { adminErrorText, isNoServer, useAdminDomains, useAdminLoad, useDomainParam } from '@/hooks/use-admin'
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@imapio/ui/components/alert-dialog'
import { Button } from '@imapio/ui/components/button'
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@imapio/ui/components/dialog'
import { Input } from '@imapio/ui/components/input'
import { Label } from '@imapio/ui/components/label'
import { Notice } from '@imapio/ui/components/notice'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@imapio/ui/components/select'
import { Switch } from '@imapio/ui/components/switch'
import { Textarea } from '@imapio/ui/components/textarea'
import { UnavailableIf } from '@/components/unavailable'
import { useOfflineReason } from '@/context/connection-context'
import { useNotify } from '@/context/notify-context'
import {
  addAlias,
  addMailboxAddress,
  deleteAlias,
  listAliases,
  listMailboxes,
  removeMailboxAddress,
  updateAlias,
} from '@/lib/api'
import type { AdminAlias, AdminMailbox } from '@imapio/api/types'
import { useT } from '@/i18n'

export function AddressesSection() {
  const t = useT()
  const domains = useAdminDomains()
  const [domain, setDomain] = useDomainParam(domains.data)
  const noServer = isNoServer(domains.error)

  return (
    <div className="flex flex-col gap-6">
      <AdminHeader title="settings.section.addresses" />

      {domains.error !== null && (
        <AdminLoadError error={domains.error} fallback="settings.admin.domains.loadFailed" onRetry={domains.reload} />
      )}

      {domains.data === null && domains.error === null && <AdminListSkeleton />}

      {domains.data !== null && domains.data.length === 0 && (
        <p className="text-sm text-muted-foreground">{t('settings.admin.domains.none')}</p>
      )}

      {domains.data !== null && <DomainPicker domains={domains.data} value={domain} onChange={setDomain} />}

      {domain && !noServer && (
        <>
          <ExtraAddresses key={`extra-${domain}`} domain={domain} />
          <Aliases key={`aliases-${domain}`} domain={domain} />
        </>
      )}
    </div>
  )
}

function ExtraAddresses({ domain }: { domain: string }) {
  const t = useT()
  const id = useId()
  const notify = useNotify()
  const offlineReason = useOfflineReason()
  const load = useCallback(() => listMailboxes(domain), [domain])
  const { data: mailboxes, error, reload } = useAdminLoad(load)
  const [picked, setPicked] = useState('')
  const [extra, setExtra] = useState('')
  const [busy, setBusy] = useState(false)
  const [formError, setFormError] = useState<string | null>(null)
  const [removing, setRemoving] = useState<string | null>(null)

  const owner = mailboxes?.some((mailbox) => mailbox.address === picked) ? picked : (mailboxes?.[0]?.address ?? '')
  const extras = (mailboxes ?? []).flatMap((mailbox) => mailbox.addresses.map((address) => ({ address, mailbox: mailbox.address })))

  async function handleAdd(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const address = extra.trim()
    if (!owner || !address) return
    setBusy(true)
    setFormError(null)
    try {
      await addMailboxAddress(owner, address)
      setExtra('')
      reload()
    } catch (err) {
      setFormError(adminErrorText(err, 'settings.admin.extra.addFailed'))
    } finally {
      setBusy(false)
    }
  }

  async function handleRemove(mailbox: string, address: string) {
    const startedAt = Date.now()
    setRemoving(address)
    try {
      await removeMailboxAddress(mailbox, address)
      reload()
    } catch (err) {
      notify({ tone: 'danger', text: adminErrorText(err, 'settings.admin.extra.removeFailed'), startedAt })
    } finally {
      setRemoving(null)
    }
  }

  return (
    <section className="flex flex-col gap-3" aria-labelledby={`${id}-title`}>
      <h3 id={`${id}-title`} className="text-base font-semibold">
        {t('settings.admin.extra.title')}
      </h3>

      {error !== null && <AdminLoadError error={error} fallback="settings.admin.mailboxes.loadFailed" onRetry={reload} />}
      {mailboxes === null && error === null && <AdminListSkeleton rows={1} />}

      {mailboxes !== null && mailboxes.length === 0 && (
        <p className="text-sm text-muted-foreground">{t('settings.admin.mailboxes.none')}</p>
      )}

      {mailboxes !== null && mailboxes.length > 0 && (
        <>
          <form className="flex max-w-2xl flex-col gap-3 sm:flex-row sm:items-end" onSubmit={(event) => void handleAdd(event)}>
            <div className="flex min-w-0 flex-1 flex-col gap-1.5">
              <Label htmlFor={`${id}-address`}>{t('settings.admin.address')}</Label>
              <Input
                id={`${id}-address`}
                type="email"
                required
                autoComplete="off"
                spellCheck={false}
                placeholder={`hello@${domain}`}
                value={extra}
                aria-invalid={formError !== null}
                aria-describedby={formError !== null ? `${id}-error` : undefined}
                onChange={(event) => setExtra(event.target.value)}
              />
            </div>
            <div className="flex min-w-0 flex-1 flex-col gap-1.5">
              <Label htmlFor={`${id}-mailbox`}>{t('settings.admin.extra.mailbox')}</Label>
              <MailboxSelect id={`${id}-mailbox`} mailboxes={mailboxes} value={owner} onChange={setPicked} />
            </div>
            <UnavailableIf reason={offlineReason}>
              <Button type="submit" disabled={busy} className="self-start sm:self-auto">
                {t('settings.admin.extra.add')}
              </Button>
            </UnavailableIf>
          </form>
          {formError !== null && (
            <p id={`${id}-error`} role="alert" className="-mt-1.5 text-sm text-destructive">
              {formError}
            </p>
          )}

          {extras.length === 0 ? (
            <p className="text-sm text-muted-foreground">{t('settings.admin.extra.none')}</p>
          ) : (
            <ul className="flex max-w-2xl flex-col gap-1">
              {extras.map((item) => (
                <li key={item.address} className="flex items-center gap-3 rounded-lg border p-3 text-sm">
                  <span className="flex min-w-0 flex-1 flex-col">
                    <span className="break-all">{item.address}</span>
                    <span className="text-xs break-all text-muted-foreground">{item.mailbox}</span>
                  </span>
                  <UnavailableIf reason={offlineReason}>
                    <Button
                      type="button"
                      variant="ghost"
                      size="sm"
                      aria-label={t('settings.admin.extra.removeNamed', { address: item.address })}
                      disabled={removing === item.address}
                      onClick={() => void handleRemove(item.mailbox, item.address)}
                    >
                      {t('settings.admin.extra.remove')}
                    </Button>
                  </UnavailableIf>
                </li>
              ))}
            </ul>
          )}
        </>
      )}
    </section>
  )
}

function MailboxSelect({
  id,
  mailboxes,
  value,
  onChange,
}: {
  id: string
  mailboxes: AdminMailbox[]
  value: string
  onChange: (address: string) => void
}) {
  return (
    <Select
      value={value}
      onValueChange={(next) => {
        if (next) onChange(next)
      }}
      items={mailboxes.map((mailbox) => ({ value: mailbox.address, label: mailbox.address }))}
    >
      <SelectTrigger id={id} className="w-full">
        <SelectValue />
      </SelectTrigger>
      <SelectContent>
        {mailboxes.map((mailbox) => (
          <SelectItem key={mailbox.address} value={mailbox.address}>
            <span className="truncate">{mailbox.address}</span>
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  )
}

/** Members as typed: one per line, or split by commas or spaces. */
function parseMembers(text: string): string[] {
  return [...new Set(text.split(/[\s,;]+/).map((item) => item.trim()).filter(Boolean))]
}

function Aliases({ domain }: { domain: string }) {
  const t = useT()
  const id = useId()
  const notify = useNotify()
  const offlineReason = useOfflineReason()
  const load = useCallback(() => listAliases(domain), [domain])
  const { data: aliases, error, reload } = useAdminLoad(load)
  // null: closed; 'new': a new alias; else the alias edited.
  const [editing, setEditing] = useState<AdminAlias | 'new' | null>(null)
  const [deleting, setDeleting] = useState<AdminAlias | null>(null)
  const [switching, setSwitching] = useState<string | null>(null)

  async function setPublic(alias: AdminAlias, value: boolean) {
    const startedAt = Date.now()
    setSwitching(alias.address)
    try {
      await updateAlias({ ...alias, public: value })
      reload()
    } catch (err) {
      notify({ tone: 'danger', text: adminErrorText(err, 'settings.admin.aliases.saveFailed'), startedAt })
    } finally {
      setSwitching(null)
    }
  }

  return (
    <section className="flex flex-col gap-3" aria-labelledby={`${id}-title`}>
      <div className="flex max-w-2xl items-center justify-between gap-2">
        <h3 id={`${id}-title`} className="text-base font-semibold">
          {t('settings.admin.aliases.title')}
        </h3>
        <UnavailableIf reason={offlineReason}>
          <Button type="button" variant="outline" size="sm" onClick={() => setEditing('new')}>
            <PlusIcon data-icon="inline-start" />
            {t('settings.admin.aliases.new')}
          </Button>
        </UnavailableIf>
      </div>

      {error !== null && <AdminLoadError error={error} fallback="settings.admin.aliases.loadFailed" onRetry={reload} />}
      {aliases === null && error === null && <AdminListSkeleton rows={1} />}

      {aliases !== null && aliases.length === 0 && <p className="text-sm text-muted-foreground">{t('settings.admin.aliases.none')}</p>}

      {aliases !== null && aliases.length > 0 && (
        <ul className="flex max-w-2xl flex-col gap-1">
          {aliases.map((alias) => {
            const switchId = `${id}-public-${alias.address}`
            return (
              <li key={alias.address} className="flex flex-col gap-2 rounded-lg border p-3 text-sm sm:flex-row sm:items-center sm:gap-3">
                <span className="flex min-w-0 flex-1 flex-col gap-0.5">
                  <span className="break-all">{alias.address}</span>
                  <span className="text-xs break-all text-muted-foreground">{alias.members.join(', ')}</span>
                </span>
                <span className="flex flex-wrap items-center gap-3">
                  <span className="flex items-center gap-2">
                    <Switch
                      id={switchId}
                      size="sm"
                      checked={alias.public}
                      disabled={switching === alias.address || offlineReason !== undefined}
                      onCheckedChange={(checked) => void setPublic(alias, checked)}
                    />
                    <Label htmlFor={switchId} className="text-xs font-normal text-muted-foreground">
                      {t('settings.admin.aliases.public')}
                    </Label>
                  </span>
                  <span className="flex gap-2">
                    <UnavailableIf reason={offlineReason}>
                      <Button type="button" variant="outline" size="sm" onClick={() => setEditing(alias)}>
                        {t('settings.admin.aliases.edit')}
                      </Button>
                    </UnavailableIf>
                    <UnavailableIf reason={offlineReason}>
                      <Button
                        type="button"
                        variant="ghost"
                        size="sm"
                        className="hover:text-destructive"
                        aria-label={t('settings.admin.aliases.deleteNamed', { address: alias.address })}
                        onClick={() => setDeleting(alias)}
                      >
                        {t('settings.shared.deleteEllipsis')}
                      </Button>
                    </UnavailableIf>
                  </span>
                </span>
              </li>
            )
          })}
        </ul>
      )}

      <AliasDialog domain={domain} alias={editing} onClose={() => setEditing(null)} onSaved={reload} />
      <DeleteAliasDialog alias={deleting} onClose={() => setDeleting(null)} onDeleted={reload} />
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
      setError(t('settings.admin.aliases.membersNeeded'))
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
      setError(adminErrorText(err, 'settings.admin.aliases.saveFailed'))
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
      <DialogContent>
        <DialogHeader>
          <DialogTitle className="break-all">
            {creating || kept === null ? t('settings.admin.aliases.newTitle') : kept.address}
          </DialogTitle>
        </DialogHeader>
        {error && <Notice tone="danger">{error}</Notice>}
        <form id={`${id}-form`} className="flex flex-col gap-4" onSubmit={(event) => void handleSubmit(event)}>
          {creating && (
            <div className="flex flex-col gap-1.5">
              <Label htmlFor={`${id}-name`}>{t('settings.admin.address')}</Label>
              <div className="flex items-center gap-1.5">
                <Input
                  id={`${id}-name`}
                  required
                  autoFocus
                  autoComplete="off"
                  spellCheck={false}
                  className="min-w-0 flex-1"
                  value={name}
                  disabled={pending}
                  onChange={(event) => setName(event.target.value)}
                />
                <span className="max-w-[60%] truncate text-sm text-muted-foreground">@{domain}</span>
              </div>
            </div>
          )}
          <div className="flex flex-col gap-1.5">
            <Label htmlFor={`${id}-members`}>{t('settings.admin.aliases.members')}</Label>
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
            <Label htmlFor={`${id}-public`}>{t('settings.admin.aliases.public')}</Label>
          </div>
        </form>
        <DialogFooter>
          <Button type="submit" form={`${id}-form`} disabled={pending}>
            {creating ? t('settings.admin.aliases.create') : t('settings.admin.aliases.save')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

function DeleteAliasDialog({ alias, onClose, onDeleted }: { alias: AdminAlias | null; onClose: () => void; onDeleted: () => void }) {
  const t = useT()
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [kept, setKept] = useState(alias)
  if (alias !== null && alias !== kept) {
    setKept(alias)
    setError(null)
  }

  async function handleConfirm() {
    if (alias === null) return
    setPending(true)
    setError(null)
    try {
      await deleteAlias(alias.address)
      onClose()
      onDeleted()
    } catch (err) {
      setError(adminErrorText(err, 'settings.admin.aliases.deleteFailed'))
    } finally {
      setPending(false)
    }
  }

  return (
    <AlertDialog
      open={alias !== null}
      onOpenChange={(open) => {
        if (!open && !pending) onClose()
      }}
    >
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle className="break-all">{t('settings.shared.deleteConfirm', { name: kept?.address ?? '' })}</AlertDialogTitle>
        </AlertDialogHeader>
        {error && <Notice tone="danger">{error}</Notice>}
        <AlertDialogFooter>
          <AlertDialogCancel disabled={pending}>{t('common.cancel')}</AlertDialogCancel>
          <AlertDialogAction variant="destructive" disabled={pending} focusableWhenDisabled onClick={() => void handleConfirm()}>
            {t('settings.admin.aliases.delete')}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}
