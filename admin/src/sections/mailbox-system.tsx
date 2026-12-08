/**
 * A mailbox used by a system, as Eigenpost's own system mail: the action that makes it one (the address
 * typed first) or back, and while it is, the send keys it sends with. A system mailbox refuses every
 * sign-in, its password included; it only sends, through submission, with a send key as the password.
 * Only the Eigenpost build of mox knows either.
 */
import { useCallback, useId, useState } from 'react'
import { ApiError, createSendKey, listSendKeys, removeSendKey, setMailboxSystem } from '@eigenpost/api'
import type { CreatedSendKey, SendKey } from '@eigenpost/api/types'
import { Button } from '@eigenpost/ui/components/button'
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@eigenpost/ui/components/dialog'
import { Input } from '@eigenpost/ui/components/input'
import { Label } from '@eigenpost/ui/components/label'
import { Notice } from '@eigenpost/ui/components/notice'
import { KeyRoundIcon } from 'lucide-react'
import { UnavailableIf } from '@eigenpost/ui/components/unavailable'
import { AdminListSkeleton, AdminLoadError, ConfirmDialog, CopyButton, SectionHeading, TypeToConfirmDialog } from '@/sections/admin-shared'
import { EntryField, EntryList, type ListEntry } from '@/sections/access-rows'
import { adminErrorText, useAdminLoad, type Loaded } from '@/use-admin'
import { useOfflineReason } from '@/offline'
import { formatDay } from '@/format'
import { useT } from '@/i18n'

function isNotSupported(err: unknown): boolean {
  return err instanceof ApiError && err.code === 'not_supported'
}

/** The longest name a send key takes. */
const KEY_NAME_MAX = 64

export function SystemMailbox({
  address,
  system,
  onChanged,
}: {
  address: string
  system: boolean
  onChanged: (system: boolean) => void
}) {
  const t = useT()
  const id = useId()
  const offlineReason = useOfflineReason()
  // Keys are listed even while it isn't one: the answer also says whether the mail server knows system mailboxes.
  const load = useCallback(() => listSendKeys(address), [address])
  const keys = useAdminLoad(load)
  const [refused, setRefused] = useState(false)
  const [asking, setAsking] = useState(false)
  const notSupported = refused || isNotSupported(keys.error)
  const reason = notSupported ? t('admin.system.notSupported') : offlineReason

  async function change(to: boolean) {
    try {
      await setMailboxSystem(address, to)
    } catch (err) {
      if (isNotSupported(err)) setRefused(true)
      throw err
    }
    onChanged(to)
  }

  return (
    <section className="flex flex-col gap-3" aria-labelledby={`${id}-title`}>
      <SectionHeading
        id={`${id}-title`}
        title={t('admin.system.title')}
        description={system ? t('admin.system.meaning') : t('admin.system.offer')}
      />
      {system && !notSupported && <SendKeys address={address} keys={keys} />}
      <div className="flex flex-wrap gap-2">
        <UnavailableIf reason={reason}>
          <Button type="button" variant="outline" onClick={() => setAsking(true)}>
            {system ? t('admin.system.turnOffAction') : t('admin.system.turnOnAction')}
          </Button>
        </UnavailableIf>
      </div>
      {/* Hard to undo by accident: the mailbox's owner loses every sign-in, so the address is typed. */}
      <TypeToConfirmDialog
        open={asking && !system}
        title={t('admin.system.turnOnTitle', { address })}
        body={t('admin.system.turnOnWarning')}
        expected={address}
        typeLabel={t('admin.mailboxes.typeAddress')}
        confirm={t('admin.system.turnOn')}
        failed="admin.system.failed"
        onConfirm={() => change(true)}
        onClose={() => setAsking(false)}
      />
      <ConfirmDialog
        open={asking && system}
        title={t('admin.system.turnOffTitle', { address })}
        body={t('admin.system.turnOffWarning')}
        confirm={t('admin.system.turnOff')}
        destructive={false}
        failed="admin.system.failed"
        onConfirm={() => change(false)}
        onClose={() => setAsking(false)}
      />
    </section>
  )
}

/** The keys a system mailbox sends with: typing a name offers it as a new key, and picking it makes the key. */
function SendKeys({ address, keys }: { address: string; keys: Loaded<SendKey[]> }) {
  const t = useT()
  const id = useId()
  const offlineReason = useOfflineReason()
  const [name, setName] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [created, setCreated] = useState<CreatedSendKey | null>(null)
  const [removing, setRemoving] = useState<string | null>(null)
  const { data, error: loadError, reload } = keys
  const removingName = data?.find((key) => key.id === removing)?.name ?? ''
  const title = t('admin.sendKeys.title')

  const entries = (data ?? []).map(
    (key): ListEntry => ({
      key: key.id,
      label: key.name,
      name: key.name,
      detail: (
        <>
          {t('admin.sendKeys.created', { date: formatDay(key.createdAt) })}
          {' · '}
          {key.lastUsedAt === null ? t('admin.sendKeys.neverUsed') : t('admin.sendKeys.lastUsed', { date: formatDay(key.lastUsedAt) })}
        </>
      ),
      icon: KeyRoundIcon,
    }),
  )

  const typed = name.trim()
  const taken = (data ?? []).some((key) => key.name === typed)
  const tooLong = typed.length > KEY_NAME_MAX
  const offered: ListEntry[] =
    typed === '' || taken || tooLong ? [] : [{ key: typed, label: typed, name: typed, detail: t('admin.sendKeys.newDetail'), icon: KeyRoundIcon }]
  const none = taken ? t('admin.access.duplicate') : tooLong ? t('admin.sendKeys.tooLong', { count: KEY_NAME_MAX }) : t('admin.sendKeys.typeName')

  async function create(keyName: string) {
    setBusy(true)
    setError(null)
    try {
      setCreated(await createSendKey(address, keyName))
      reload()
    } catch (err) {
      setError(adminErrorText(err, 'admin.sendKeys.createFailed'))
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="flex flex-col gap-2">
      <h3 id={`${id}-title`} className="text-sm font-medium">
        {title}
      </h3>
      {loadError !== null && <AdminLoadError error={loadError} fallback="admin.sendKeys.loadFailed" onRetry={reload} />}
      {data === null && loadError === null && <AdminListSkeleton rows={2} />}
      {data !== null && (
        <EntryList
          title={title}
          labelledBy={`${id}-title`}
          entries={entries}
          empty={t('admin.sendKeys.none')}
          disabled={busy || offlineReason !== undefined}
          onRemove={setRemoving}
          field={
            <EntryField
              label={t('admin.sendKeys.new')}
              placeholder={t('admin.sendKeys.name')}
              value={name}
              choices={offered}
              none={none}
              disabled={busy || offlineReason !== undefined}
              describedBy={offlineReason === undefined ? undefined : `${id}-offline`}
              onChange={(value) => {
                setName(value)
                setError(null)
              }}
              onPick={(value) => void create(value)}
            />
          }
        />
      )}
      {offlineReason !== undefined && (
        <p id={`${id}-offline`} className="text-[0.8rem] text-muted-foreground">
          {offlineReason}
        </p>
      )}
      {error !== null && (
        <p role="alert" className="text-sm text-destructive">
          {error}
        </p>
      )}
      <NewKeyDialog created={created} onClose={() => setCreated(null)} />
      <ConfirmDialog
        open={removing !== null}
        title={t('admin.sendKeys.removeTitle', { name: removingName })}
        body={t('admin.sendKeys.removeWarning')}
        confirm={t('admin.remove')}
        failed="admin.sendKeys.removeFailed"
        onConfirm={async () => {
          if (removing === null) return
          await removeSendKey(address, removing)
          reload()
        }}
        onClose={() => setRemoving(null)}
      />
    </div>
  )
}

/** A key just made, the one time it can be seen, with Copy. */
function NewKeyDialog({ created, onClose }: { created: CreatedSendKey | null; onClose: () => void }) {
  const t = useT()
  const id = useId()
  // The key stays while the dialog animates closed.
  const [kept, setKept] = useState(created)
  if (created !== null && created !== kept) setKept(created)

  return (
    <Dialog
      open={created !== null}
      onOpenChange={(next) => {
        if (!next) onClose()
      }}
    >
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle className="break-words">{kept?.name ?? ''}</DialogTitle>
        </DialogHeader>
        <div className="flex flex-col gap-3">
          <div className="flex flex-col gap-1.5">
            <Label htmlFor={`${id}-key`}>{t('admin.sendKeys.key')}</Label>
            <div className="flex items-center gap-1.5">
              <Input
                id={`${id}-key`}
                readOnly
                autoFocus
                spellCheck={false}
                className="min-w-0 flex-1 font-mono text-xs"
                value={kept?.key ?? ''}
                onFocus={(event) => event.target.select()}
              />
              <CopyButton text={kept?.key ?? ''} label={t('admin.sendKeys.copy')} />
            </div>
          </div>
          <Notice tone="warning">{t('admin.sendKeys.shownOnce')}</Notice>
        </div>
        <DialogFooter>
          <Button type="button" onClick={onClose}>
            {t('admin.sendKeys.done')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
