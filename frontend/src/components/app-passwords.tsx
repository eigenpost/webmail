/**
 * App passwords: one password per phone or mail app, for a mailbox on the bundled server, which
 * those apps can't sign in to with Eigenpost. Settings → Security and devices lists and removes them; Create,
 * here and in the calendar's phone setup, asks the name (and what it is for), then verifies, then
 * shows the password once with what else the device asks for. Closing that view loses the password
 * for good: only its hash is kept.
 */
import { useCallback, useEffect, useId, useState } from 'react'
import { SmartphoneIcon } from 'lucide-react'
import type { AppPassword, AppPasswordScope } from '@eigenpost/api/types'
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
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@eigenpost/ui/components/dialog'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@eigenpost/ui/components/select'
import { Skeleton } from '@eigenpost/ui/components/skeleton'
import { StatusBadge } from '@eigenpost/ui/components/status-badge'
import { UnavailableIf } from '@eigenpost/ui/components/unavailable'
import { useNotify } from '@eigenpost/ui/lib/notify'
import { cn } from '@eigenpost/ui/lib/utils'
import { formatFullDate, formatMessageDate } from '@eigenpost/i18n/format-date'
import { AddDeviceDialog } from '@/components/add-device'
import { ROW, SettingRow, SettingsGroup } from '@/components/settings/rows'
import { AppPasswordSteps, CreatedView, MakeOnce } from '@/components/app-password-steps'
import { useOffline, useOfflineReason } from '@/context/connection-context'
import { useAccounts } from '@/hooks/use-accounts'
import { useClock } from '@/hooks/use-clock'
import { useSession } from '@/hooks/use-session'
import { accountAddress } from '@/lib/account-address'
import { SCOPE_LABEL } from '@/lib/app-password-scope'
import { ApiError, createAppPassword, listAppPasswords, removeAppPassword } from '@/lib/api'
import { t as translate, useT } from '@/i18n'

/** One account's app passwords as loaded: the list, the mailbox can't have them, or a failure. */
type Loaded =
  | { for: string; kind: 'list'; items: AppPassword[] }
  | { for: string; kind: 'unavailable' }
  | { for: string; kind: 'error'; message: string }

/** Settings → Security and devices → Devices: Add a device and the app passwords, for one account at a time. */
export function AppPasswordsSection() {
  const t = useT()
  const id = useId()
  const { activeAccountId } = useSession()
  const { data: accounts } = useAccounts()
  const [pickedAccountId, setPickedAccountId] = useState<string | null>(null)
  const accountId =
    (pickedAccountId !== null && accounts?.some((a) => a.id === pickedAccountId) ? pickedAccountId : null) ??
    activeAccountId ??
    accounts?.find((a) => a.isPrimary)?.id ??
    accounts?.[0]?.id ??
    ''
  const account = accounts?.find((a) => a.id === accountId)
  const offline = useOffline()
  const offlineReason = useOfflineReason()
  const [loaded, setLoaded] = useState<Loaded | null>(null)
  const [version, setVersion] = useState(0)
  const [creating, setCreating] = useState(false)
  const [addingDevice, setAddingDevice] = useState(false)
  // The one to remove stays set while its dialog animates closed, so the title keeps its name.
  const [removing, setRemoving] = useState<AppPassword | null>(null)
  const [confirming, setConfirming] = useState(false)
  const notify = useNotify()

  useEffect(() => {
    if (!accountId || offline) return
    let cancelled = false
    listAppPasswords(accountId)
      .then((list) => {
        if (cancelled) return
        setLoaded(list.appPasswords ? { for: accountId, kind: 'list', items: list.items } : { for: accountId, kind: 'unavailable' })
      })
      .catch((err: unknown) => {
        if (cancelled) return
        setLoaded({
          for: accountId,
          kind: 'error',
          message: err instanceof ApiError && err.message ? err.message : translate('settings.appPasswords.loadFailed'),
        })
      })
    return () => {
      cancelled = true
    }
  }, [accountId, version, offline])

  const current = loaded !== null && loaded.for === accountId ? loaded : null
  const reload = useCallback(() => setVersion((value) => value + 1), [])
  const unavailableReason =
    current?.kind === 'unavailable' ? t('settings.appPasswords.unavailable') : current?.kind === 'list' ? offlineReason : undefined

  async function confirmRemove() {
    if (removing === null) return
    const startedAt = Date.now()
    const target = removing
    setConfirming(false)
    try {
      await removeAppPassword(accountId, target.id)
      notify({ tone: 'success', text: t('settings.appPasswords.removed', { name: target.name }), startedAt })
    } catch (err) {
      // Already gone is what was asked for.
      if (!(err instanceof ApiError && err.code === 'not_found')) {
        notify({
          tone: 'danger',
          text: err instanceof ApiError && err.message ? err.message : t('settings.appPasswords.removeFailed'),
          startedAt,
        })
      }
    } finally {
      reload()
    }
  }

  const ready = current?.kind === 'list' || current?.kind === 'unavailable'

  return (
    <SettingsGroup
      anchor="addDevice"
      title={t('settings.security.devices')}
      actions={
        ready && (
          <UnavailableIf reason={unavailableReason}>
            <Button type="button" variant="outline" size="sm" className="pointer-coarse:h-11" onClick={() => setAddingDevice(true)}>
              <SmartphoneIcon />
              {t('settings.devices.add')}
            </Button>
          </UnavailableIf>
        )
      }
    >
      {accounts && accounts.length > 1 && (
        <SettingRow label={t('settings.shared.account')} labelId={`${id}-account`}>
          <Select
            value={accountId}
            onValueChange={(value) => {
              if (value) setPickedAccountId(value)
            }}
            items={accounts.map((account) => ({ value: account.id, label: accountAddress(account) }))}
          >
            <SelectTrigger aria-labelledby={`${id}-account`} className="w-64 max-w-full">
              <SelectValue />
            </SelectTrigger>
            <SelectContent align="end">
              {accounts.map((account) => (
                <SelectItem key={account.id} value={account.id}>
                  <span className="truncate">{accountAddress(account)}</span>
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </SettingRow>
      )}

      <SettingRow
        anchor="appPasswords"
        label={t('settings.appPasswords.title')}
        description={
          current?.kind === 'unavailable'
            ? t('settings.appPasswords.unavailable')
            : current?.kind === 'list' && current.items.length === 0
              ? t('settings.appPasswords.none')
              : undefined
        }
      >
        {ready && (
          <UnavailableIf reason={unavailableReason}>
            <Button type="button" variant="outline" size="sm" className="pointer-coarse:h-11" onClick={() => setCreating(true)}>
              {t('settings.appPasswords.create')}
            </Button>
          </UnavailableIf>
        )}
      </SettingRow>

      {current?.kind === 'error' && (
        <div role="alert" className={cn(ROW, 'flex flex-wrap items-center gap-2 text-sm text-destructive')}>
          <span>{current.message}</span>
          <Button type="button" variant="outline" size="xs" onClick={reload}>
            {t('settings.shared.retry')}
          </Button>
        </div>
      )}

      {accountId && current === null && (
        <div role="status" className={ROW}>
          <span className="sr-only">{t('settings.appPasswords.loading')}</span>
          <Skeleton className="h-10 w-full" />
        </div>
      )}

      {current?.kind === 'list' && current.items.length > 0 && (
        <ul aria-label={t('settings.appPasswords.title')} className="flex flex-col divide-y">
          {current.items.map((item) => (
            <AppPasswordRow
              key={item.id}
              item={item}
              offlineReason={offlineReason}
              onRemove={() => {
                setRemoving(item)
                setConfirming(true)
              }}
            />
          ))}
        </ul>
      )}

      {/* Stays mounted while the list reloads behind it, so a failed reload can't take the password away. */}
      {accountId && (
        <CreateAppPasswordDialog
          open={creating}
          onOpenChange={setCreating}
          accountId={accountId}
          taken={current?.kind === 'list' ? current.items.map((item) => item.name) : null}
          onCreated={reload}
        />
      )}
      {accountId && (
        <AddDeviceDialog
          open={addingDevice}
          onOpenChange={(next) => {
            setAddingDevice(next)
            // Closed: the list shows the new password, or drops one an expired link took away.
            if (!next) reload()
          }}
          accountId={accountId}
          address={account ? accountAddress(account) : ''}
          scope="both"
          taken={current?.kind === 'list' ? current.items.map((item) => item.name) : null}
          onCreated={reload}
        />
      )}

      <AlertDialog open={confirming} onOpenChange={setConfirming}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle className="break-words">{t('settings.appPasswords.removeConfirm', { name: removing?.name ?? '' })}</AlertDialogTitle>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t('common.cancel')}</AlertDialogCancel>
            <AlertDialogAction variant="destructive" onClick={() => void confirmRemove()}>
              {t('settings.appPasswords.remove')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </SettingsGroup>
  )
}

function AppPasswordRow({ item, offlineReason, onRemove }: { item: AppPassword; offlineReason: string | undefined; onRemove: () => void }) {
  const t = useT()
  const clock = useClock()
  return (
    <li className={cn(ROW, 'flex flex-wrap items-center justify-between gap-x-6 gap-y-2.5')}>
      <div className="flex min-w-0 flex-[1_1_12rem] flex-col gap-0.5">
        <div className="flex flex-wrap items-center gap-2">
          <span className="min-w-0 text-sm font-medium wrap-anywhere">{item.name}</span>
          <StatusBadge tone="neutral">{t(SCOPE_LABEL[item.scope])}</StatusBadge>
        </div>
        <span className="text-xs wrap-anywhere text-muted-foreground">
          <time dateTime={item.createdAt} title={formatFullDate(item.createdAt, undefined, clock)}>
            {t('settings.appPasswords.created', { date: formatMessageDate(item.createdAt, undefined, undefined, clock) })}
          </time>
          {' · '}
          {item.lastUsedAt === null ? (
            t('settings.appPasswords.neverUsed')
          ) : (
            <time dateTime={item.lastUsedAt} title={formatFullDate(item.lastUsedAt, undefined, clock)}>
              {item.lastAddress
                ? t('settings.appPasswords.lastUsedFrom', {
                    date: formatMessageDate(item.lastUsedAt, undefined, undefined, clock),
                    address: item.lastAddress,
                  })
                : t('settings.appPasswords.lastUsed', { date: formatMessageDate(item.lastUsedAt, undefined, undefined, clock) })}
            </time>
          )}
        </span>
      </div>
      <div className="shrink-0">
        <UnavailableIf reason={offlineReason}>
          <Button
            type="button"
            variant="outline"
            size="sm"
            className="pointer-coarse:h-11"
            aria-label={t('settings.appPasswords.removeNamed', { name: item.name })}
            onClick={onRemove}
          >
            {t('settings.appPasswords.remove')}
          </Button>
        </UnavailableIf>
      </div>
    </li>
  )
}

interface CreateAppPasswordDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  accountId: string
  /** Set when the place asking knows what it is for, as the calendar's phone setup; else the person picks. */
  scope?: AppPasswordScope
  /** The names the mailbox already has, refused before verifying; `null` when not known. */
  taken: readonly string[] | null
  onCreated?: () => void
}

/** Create: the name and what it is for, then verifying, then the password once. */
export function CreateAppPasswordDialog({ open, onOpenChange, accountId, scope, taken, onCreated }: CreateAppPasswordDialogProps) {
  const t = useT()
  const [shown, setShown] = useState(false)
  return (
    <Dialog
      open={open}
      // A stray click beside the password would lose it for good; Done, Esc and the close button still close.
      disablePointerDismissal={shown}
      onOpenChange={(next) => {
        if (!next) setShown(false)
        onOpenChange(next)
      }}
    >
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>{t('settings.appPasswords.createTitle')}</DialogTitle>
        </DialogHeader>
        <AppPasswordSteps
          scope={scope}
          taken={taken}
          close={() => {
            setShown(false)
            onOpenChange(false)
          }}
        >
          {({ step, name, scope: chosen, refuseName }) => (
            <MakeOnce
              step={step}
              make={(grant) => createAppPassword(accountId, { grant, name, scope: chosen })}
              failed={translate('settings.appPasswords.createFailed')}
              onRefusedName={refuseName}
              onMade={() => {
                setShown(true)
                onCreated?.()
              }}
            >
              {(created) => <CreatedView created={created} onDone={step.close} />}
            </MakeOnce>
          )}
        </AppPasswordSteps>
      </DialogContent>
    </Dialog>
  )
}
