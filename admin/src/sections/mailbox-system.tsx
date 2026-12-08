/**
 * A mailbox used by a system, as Eigenpost's own system mail: the switch that makes it one, and while it is, the send
 * keys it sends with. A system mailbox refuses every sign-in, its password included; it only sends, through
 * submission, with a send key as the password. Only the Eigenpost build of mox knows either.
 */
import { useCallback, useId, useState, type FormEvent } from 'react'
import { ApiError, createSendKey, listSendKeys, removeSendKey, setMailboxSystem } from '@eigenpost/api'
import type { CreatedSendKey, SendKey } from '@eigenpost/api/types'
import { Button } from '@eigenpost/ui/components/button'
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@eigenpost/ui/components/dialog'
import { Input } from '@eigenpost/ui/components/input'
import { Label } from '@eigenpost/ui/components/label'
import { Notice } from '@eigenpost/ui/components/notice'
import { Skeleton } from '@eigenpost/ui/components/skeleton'
import { Switch } from '@eigenpost/ui/components/switch'
import { UnavailableIf } from '@eigenpost/ui/components/unavailable'
import { KeyRoundIcon } from 'lucide-react'
import { CancelButton, ConfirmDialog, CopyButton } from '@/sections/admin-shared'
import { EntryList, type ListEntry } from '@/sections/access-rows'
import { adminErrorText, useAdminLoad, type Loaded } from '@/use-admin'
import { useOfflineReason } from '@/offline'
import { formatDay } from '@/format'
import { useT } from '@/i18n'

function isNotSupported(err: unknown): boolean {
  return err instanceof ApiError && err.code === 'not_supported'
}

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
  // Keys are listed even while the switch is off: the answer also says whether the mail server knows system mailboxes.
  const load = useCallback(() => listSendKeys(address), [address])
  const keys = useAdminLoad(load)
  const [refused, setRefused] = useState(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [confirming, setConfirming] = useState(false)
  const notSupported = refused || isNotSupported(keys.error)
  const reason = notSupported ? t('admin.system.notSupported') : offlineReason

  async function turnOff() {
    setBusy(true)
    setError(null)
    try {
      await setMailboxSystem(address, false)
      onChanged(false)
    } catch (err) {
      if (isNotSupported(err)) setRefused(true)
      else setError(adminErrorText(err, 'admin.system.failed'))
    } finally {
      setBusy(false)
    }
  }

  return (
    <section className="flex flex-col gap-3" aria-labelledby={`${id}-title`}>
      <div className="flex items-start justify-between gap-4">
        <div className="flex min-w-0 flex-col gap-0.5">
          <h3 className="text-sm font-semibold">
            <Label id={`${id}-title`} htmlFor={`${id}-switch`} className="font-semibold">
              {t('admin.system.title')}
            </Label>
          </h3>
          <p id={`${id}-meaning`} className="text-[0.8rem] text-muted-foreground">
            {t('admin.system.meaning')}
          </p>
        </div>
        <Switch
          id={`${id}-switch`}
          className="mt-0.5"
          checked={system}
          disabled={busy || reason !== undefined}
          aria-describedby={reason === undefined ? `${id}-meaning` : `${id}-meaning ${id}-reason`}
          onCheckedChange={(on) => {
            setError(null)
            if (on) setConfirming(true)
            else void turnOff()
          }}
        />
      </div>
      {reason !== undefined && (
        <p id={`${id}-reason`} className="text-[0.8rem] text-muted-foreground">
          {reason}
        </p>
      )}
      {error !== null && (
        <p role="alert" className="text-sm text-destructive">
          {error}
        </p>
      )}
      {system && !notSupported && <SendKeys address={address} keys={keys} />}
      <ConfirmDialog
        open={confirming}
        title={t('admin.system.turnOnTitle', { address })}
        body={t('admin.system.turnOnWarning')}
        confirm={t('admin.system.turnOn')}
        failed="admin.system.failed"
        onConfirm={async () => {
          try {
            await setMailboxSystem(address, true)
          } catch (err) {
            if (isNotSupported(err)) setRefused(true)
            throw err
          }
          onChanged(true)
        }}
        onClose={() => setConfirming(false)}
      />
    </section>
  )
}

function SendKeys({ address, keys }: { address: string; keys: Loaded<SendKey[]> }) {
  const t = useT()
  const id = useId()
  const offlineReason = useOfflineReason()
  const [creating, setCreating] = useState(false)
  const [removing, setRemoving] = useState<string | null>(null)
  const { data, error, reload } = keys
  const removingName = data?.find((key) => key.id === removing)?.name ?? ''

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

  return (
    <div className="flex flex-col gap-2">
      <div className="flex items-center justify-between gap-2">
        <h4 id={`${id}-title`} className="text-sm font-semibold">
          {t('admin.sendKeys.title')}
        </h4>
        <UnavailableIf reason={offlineReason}>
          <Button type="button" variant="outline" size="sm" onClick={() => setCreating(true)}>
            {t('admin.sendKeys.new')}
          </Button>
        </UnavailableIf>
      </div>
      {error !== null && (
        <Notice
          tone="danger"
          action={
            <Button type="button" variant="outline" size="sm" onClick={reload}>
              {t('admin.retry')}
            </Button>
          }
        >
          {adminErrorText(error, 'admin.sendKeys.loadFailed')}
        </Notice>
      )}
      {data === null && error === null && <Skeleton className="h-16 w-full" />}
      {data !== null && (
        <EntryList
          title={t('admin.sendKeys.title')}
          labelledBy={`${id}-title`}
          entries={entries}
          empty={t('admin.sendKeys.none')}
          disabled={offlineReason !== undefined}
          onRemove={setRemoving}
        />
      )}
      <NewSendKeyDialog
        open={creating}
        address={address}
        onCreated={reload}
        onClose={() => setCreating(false)}
      />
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

/** Names a new key, then shows it the one time it can be seen, with Copy. */
function NewSendKeyDialog({
  open,
  address,
  onCreated,
  onClose,
}: {
  open: boolean
  address: string
  onCreated: () => void
  onClose: () => void
}) {
  const t = useT()
  const id = useId()
  const [name, setName] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [created, setCreated] = useState<CreatedSendKey | null>(null)

  function close() {
    if (busy) return
    setName('')
    setError(null)
    setCreated(null)
    onClose()
  }

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setBusy(true)
    setError(null)
    try {
      const key = await createSendKey(address, name.trim())
      setCreated(key)
      onCreated()
    } catch (err) {
      setError(adminErrorText(err, 'admin.sendKeys.createFailed'))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!next) close()
      }}
    >
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle className="break-words">{created === null ? t('admin.sendKeys.newTitle') : created.name}</DialogTitle>
        </DialogHeader>
        {created === null ? (
          <form id={`${id}-form`} className="flex flex-col gap-1.5" onSubmit={(event) => void handleSubmit(event)}>
            <Label htmlFor={`${id}-name`}>{t('admin.sendKeys.name')}</Label>
            <Input
              id={`${id}-name`}
              required
              autoFocus
              autoComplete="off"
              maxLength={64}
              value={name}
              disabled={busy}
              aria-invalid={error !== null}
              aria-describedby={error !== null ? `${id}-error` : undefined}
              onChange={(event) => setName(event.target.value)}
            />
            {error !== null && (
              <p id={`${id}-error`} role="alert" className="text-sm text-destructive">
                {error}
              </p>
            )}
          </form>
        ) : (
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
                  value={created.key}
                  onFocus={(event) => event.target.select()}
                />
                <CopyButton text={created.key} label={t('admin.sendKeys.copy')} />
              </div>
            </div>
            <Notice tone="warning">{t('admin.sendKeys.shownOnce')}</Notice>
          </div>
        )}
        <DialogFooter>
          {created === null ? (
            <>
              <CancelButton disabled={busy} />
              <Button type="submit" form={`${id}-form`} disabled={busy}>
                {t('admin.sendKeys.create')}
              </Button>
            </>
          ) : (
            <Button type="button" onClick={close}>
              {t('admin.sendKeys.done')}
            </Button>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
