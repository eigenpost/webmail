/**
 * Settings → Contacts: the person's address book. It lives on their mail server
 * where that has one, else in Eigenpost; the page says so only when it can't be reached.
 */
import { useEffect, useId, useRef, useState, type FormEvent } from 'react'
import { CopyIcon, Trash2Icon, UserPenIcon } from 'lucide-react'
import { ActionMenu } from '@/components/action-menu'
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@eigenpost/ui/components/alert-dialog'
import { Button } from '@eigenpost/ui/components/button'
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@eigenpost/ui/components/dialog'
import { Input } from '@eigenpost/ui/components/input'
import { Label } from '@eigenpost/ui/components/label'
import { Notice } from '@eigenpost/ui/components/notice'
import { Skeleton } from '@eigenpost/ui/components/skeleton'
import { Textarea } from '@eigenpost/ui/components/textarea'
import { useNotify } from '@eigenpost/ui/lib/notify'
import { cn } from '@eigenpost/ui/lib/utils'
import { EmptyState, ROW, ROWS, SettingsPage } from '@/components/settings/rows'
import { contactsChanged } from '@/hooks/use-contacts'
import { useCopyText } from '@eigenpost/ui/hooks/use-copy-text'
import {
  ApiError,
  addContact,
  deleteContact,
  exportContacts,
  getContactsSource,
  importContacts,
  listContacts,
  updateContact,
} from '@/lib/api'
import type { Contact, ContactsSource } from '@eigenpost/api/types'
import { lowerText } from '@eigenpost/i18n/locale-text'
import { t as translate, useT } from '@/i18n'
import { UnavailableIf } from '@eigenpost/ui/components/unavailable'
import { useOfflineReason } from '@/context/connection-context'

export type Editing = { contact: Contact | null } | null

function message(err: unknown): string {
  if (err instanceof ApiError && err.code === 'contact_exists') return translate('settings.contacts.exists')
  return err instanceof ApiError && err.message ? err.message : translate('settings.shared.somethingWrong')
}

export function ContactsSettingsSection() {
  const t = useT()
  const [source, setSource] = useState<ContactsSource | null>(null)
  const [contacts, setContacts] = useState<Contact[] | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [query, setQuery] = useState('')
  const [editing, setEditing] = useState<Editing>(null)
  const [version, setVersion] = useState(0)
  const fileRef = useRef<HTMLInputElement>(null)
  const notify = useNotify()
  const copy = useCopyText()
  const [deleting, setDeleting] = useState<Contact | null>(null)

  async function handleDeleteConfirm() {
    const contact = deleting
    setDeleting(null)
    if (contact === null) return
    try {
      await deleteContact(contact.id)
      contactsChanged()
      reload()
    } catch (err) {
      notify({ tone: 'danger', text: message(err) })
    }
  }

  useEffect(() => {
    let current = true
    void getContactsSource()
      .then((found) => {
        if (current) setSource(found)
        return found.available ? listContacts() : null
      })
      .then((list) => {
        if (current && list) setContacts(list)
      })
      .catch((err: unknown) => {
        if (current) setError(message(err))
      })
    return () => {
      current = false
    }
  }, [version])

  function reload() {
    contactsChanged()
    setVersion((v) => v + 1)
  }

  async function handleImport(file: File) {
    const startedAt = Date.now()
    try {
      const { added, skipped } = await importContacts(file)
      notify({ tone: 'neutral', text: t('settings.contacts.imported', { added, skipped }), startedAt })
      reload()
    } catch (err) {
      notify({ tone: 'danger', text: message(err), startedAt })
    }
  }

  async function handleExport() {
    const startedAt = Date.now()
    try {
      const blob = await exportContacts()
      const url = URL.createObjectURL(blob)
      const link = document.createElement('a')
      link.href = url
      link.download = 'contacts.vcf'
      link.click()
      URL.revokeObjectURL(url)
    } catch (err) {
      notify({ tone: 'danger', text: message(err), startedAt })
    }
  }

  // Names lowercase by the interface language; addresses are ASCII-cased and keep plain lowercasing.
  const nameQuery = lowerText(query.trim())
  const addressQuery = query.trim().toLowerCase()
  const shown =
    contacts?.filter(
      (c) => !addressQuery || lowerText(c.name).includes(nameQuery) || c.addresses.some((a) => a.includes(addressQuery)),
    ) ?? []
  const unreachable = source !== null && !source.available

  const addButton = (
    <Button type="button" variant="outline" size="sm" disabled={unreachable} onClick={() => setEditing({ contact: null })}>
      {t('settings.contacts.addEllipsis')}
    </Button>
  )

  return (
    <SettingsPage
      title={t('settings.section.contacts')}
      actions={
        <div className="flex flex-wrap gap-2">
          <Button type="button" variant="outline" size="sm" disabled={unreachable} onClick={() => fileRef.current?.click()}>
            {t('settings.contacts.import')}
          </Button>
          <UnavailableIf reason={contacts?.length === 0 ? t('settings.contacts.nothingToExport') : undefined}>
            <Button type="button" variant="outline" size="sm" disabled={!contacts} onClick={() => void handleExport()}>
              {t('settings.contacts.export')}
            </Button>
          </UnavailableIf>
          {/* Beside the title once there are contacts, or when there's no list to put it in; while the
              list loads it waits, so it doesn't jump into the empty card. */}
          {(contacts === null ? Boolean(error) || unreachable : contacts.length > 0) && addButton}
          <input
            ref={fileRef}
            type="file"
            accept=".vcf,text/vcard"
            className="hidden"
            onChange={(event) => {
              const file = event.target.files?.[0]
              event.target.value = ''
              if (file) void handleImport(file)
            }}
          />
        </div>
      }
    >
      {unreachable && <Notice tone="danger">{t('settings.contacts.unreachable')}</Notice>}
      {error && (
        <Notice
          tone="danger"
          action={
            <Button
              type="button"
              variant="outline"
              size="sm"
              onClick={() => {
                setError(null)
                setVersion((v) => v + 1)
              }}
            >
              {t('settings.shared.retry')}
            </Button>
          }
        >
          {error}
        </Notice>
      )}

      {contacts === null && !error && !unreachable && (
        <div className={ROWS} role="status">
          <span className="sr-only">{t('settings.contacts.loading')}</span>
          {Array.from({ length: 4 }).map((_, i) => (
            <div key={i} className={ROW}>
              <Skeleton className="h-9 w-full" />
            </div>
          ))}
        </div>
      )}

      {contacts !== null && (
        <section aria-label={t('settings.section.contacts')} className="flex flex-col gap-2.5">
          {contacts.length > 0 && (
            <Input
              type="search"
              aria-label={t('settings.contacts.search')}
              placeholder={t('settings.contacts.searchPlaceholder')}
              value={query}
              onChange={(event) => setQuery(event.target.value)}
            />
          )}
          {contacts.length === 0 ? (
            <div className={ROWS}>
              <EmptyState text={t('settings.contacts.none')} action={addButton} />
            </div>
          ) : (
            <ul className={ROWS}>
              {shown.map((contact) => (
                <ActionMenu
                  key={contact.id}
                  groups={[
                    [
                      { id: 'edit', label: t('settings.contacts.edit'), icon: <UserPenIcon />, run: () => setEditing({ contact }) },
                      ...(contact.addresses[0]
                        ? [{ id: 'copy', label: t('settings.shared.copyAddress'), icon: <CopyIcon />, run: () => void copy(contact.addresses[0]) }]
                        : []),
                    ],
                    [{ id: 'delete', label: t('settings.shared.deleteEllipsis'), icon: <Trash2Icon />, destructive: true, run: () => setDeleting(contact) }],
                  ]}
                >
                  <li className="first:rounded-t-xl last:rounded-b-xl">
                    <button
                      type="button"
                      onClick={() => setEditing({ contact })}
                      className="flex w-full min-w-0 flex-col items-start gap-0.5 rounded-[inherit] px-4 py-3 text-start text-sm outline-none hover:bg-muted/50 focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset"
                    >
                      <span className="max-w-full truncate font-medium" title={contact.name || contact.addresses[0]}>
                        {contact.name || contact.addresses[0]}
                      </span>
                      <span className="max-w-full truncate text-xs text-muted-foreground" title={contact.addresses.join(', ')}>
                        {contact.addresses.join(', ')}
                      </span>
                    </button>
                  </li>
                </ActionMenu>
              ))}
              {shown.length === 0 && <li className={cn(ROW, 'text-sm text-muted-foreground')}>{t('settings.contacts.noMatches')}</li>}
            </ul>
          )}
        </section>
      )}

      <ContactDialog
        editing={editing}
        onClose={() => setEditing(null)}
        onSaved={() => {
          setEditing(null)
          reload()
        }}
      />

      <AlertDialog
        open={deleting !== null}
        onOpenChange={(open) => {
          if (!open) setDeleting(null)
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle className="break-all">
              {t('settings.shared.deleteConfirm', { name: deleting?.name || deleting?.addresses[0] || '' })}
            </AlertDialogTitle>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t('common.cancel')}</AlertDialogCancel>
            <AlertDialogAction variant="destructive" onClick={() => void handleDeleteConfirm()}>
              {t('common.delete')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </SettingsPage>
  )
}

export function ContactDialog({
  editing,
  onClose,
  onSaved,
}: {
  editing: Editing
  onClose: () => void
  onSaved: () => void
}) {
  const t = useT()
  const offlineReason = useOfflineReason()
  const id = useId()
  const contact = editing?.contact ?? null
  const [name, setName] = useState('')
  const [addresses, setAddresses] = useState('')
  const [note, setNote] = useState('')
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<string | null>(null)
  // Deleting a contact can't be undone: it asks first, as the list's menu does.
  const [confirmDelete, setConfirmDelete] = useState(false)

  useEffect(() => {
    setName(contact?.name ?? '')
    setAddresses(contact?.addresses.join(', ') ?? '')
    setNote(contact?.note ?? '')
    setError(null)
  }, [editing, contact])

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const input = {
      name,
      addresses: addresses.split(/[,;\s]+/).filter(Boolean),
      note,
    }
    setPending(true)
    setError(null)
    try {
      if (contact) await updateContact(contact.id, input)
      else await addContact(input)
      onSaved()
    } catch (err) {
      setError(message(err))
    } finally {
      setPending(false)
    }
  }

  async function handleDelete() {
    if (!contact) return
    setPending(true)
    try {
      await deleteContact(contact.id)
      onSaved()
    } catch (err) {
      setError(message(err))
    } finally {
      setPending(false)
    }
  }

  return (
    <Dialog
      open={editing !== null}
      onOpenChange={(open) => {
        if (!open) onClose()
      }}
    >
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{contact ? t('settings.contacts.editTitle') : t('settings.contacts.addTitle')}</DialogTitle>
        </DialogHeader>
        {error && (
          <div role="alert" className="rounded-lg bg-destructive/10 p-3 text-sm text-destructive">
            {error}
          </div>
        )}
        <form id={`${id}-form`} className="flex flex-col gap-4" onSubmit={(event) => void handleSubmit(event)}>
          <div className="flex flex-col gap-1.5">
            <Label htmlFor={`${id}-name`}>{t('settings.contacts.name')}</Label>
            <Input id={`${id}-name`} value={name} maxLength={200} onChange={(e) => setName(e.target.value)} />
          </div>
          <div className="flex flex-col gap-1.5">
            <Label htmlFor={`${id}-addresses`}>{t('settings.contacts.email')}</Label>
            <Input
              id={`${id}-addresses`}
              required
              value={addresses}
              onChange={(e) => setAddresses(e.target.value)}
            />
          </div>
          <div className="flex flex-col gap-1.5">
            <Label htmlFor={`${id}-note`}>{t('settings.contacts.note')}</Label>
            <Textarea id={`${id}-note`} value={note} maxLength={2000} onChange={(e) => setNote(e.target.value)} />
          </div>
        </form>
        <DialogFooter>
          {contact && (
            <Button
              type="button"
              variant="ghost"
              className="hover:text-destructive sm:me-auto"
              disabled={pending}
              onClick={() => setConfirmDelete(true)}
            >
              {t('settings.shared.deleteEllipsis')}
            </Button>
          )}
          <UnavailableIf reason={offlineReason}>
            <Button type="submit" form={`${id}-form`} disabled={pending}>
              {pending ? t('settings.shared.saving') : t('common.save')}
            </Button>
          </UnavailableIf>
        </DialogFooter>
      </DialogContent>
      <AlertDialog open={confirmDelete} onOpenChange={setConfirmDelete}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle className="break-all">
              {t('settings.shared.deleteConfirm', { name: contact?.name || contact?.addresses[0] || '' })}
            </AlertDialogTitle>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t('common.cancel')}</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              onClick={() => {
                setConfirmDelete(false)
                void handleDelete()
              }}
            >
              {t('common.delete')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </Dialog>
  )
}
