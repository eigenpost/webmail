/**
 * Settings → Notifications. First whether this device gets pushes from the server while Eigenpost is
 * closed; then on or off, then, for every account alike, how new mail shows, what it
 * names and the sound; then each account's folders whose new mail notifies. All of it follows the
 * person to every device.
 *
 * Only a system notification needs the browser's permission, which is per browser: turning on
 * with system notifications on, or turning them on, asks for it. A refusal leaves notifications on
 * (the banner and the tab count need nothing) and one line under the switch says where to allow
 * them.
 *
 * Each account lists its folders but Spam, Trash, Sent, Drafts and those that only show mail kept
 * elsewhere (All mail, Starred, Important, which would count each arrival twice); its Inbox is
 * ticked until the person unticks it. A folder renamed or deleted on the server drops out of the
 * choice with the next change.
 */
import { brand } from '@eigenpost/session/brand'
import { useId, useState } from 'react'
import { ChoiceGroup } from '@/components/preference-choice-group'
import { Button } from '@eigenpost/ui/components/button'
import { Checkbox } from '@eigenpost/ui/components/checkbox'
import { Label } from '@eigenpost/ui/components/label'
import { Skeleton } from '@eigenpost/ui/components/skeleton'
import { Switch } from '@eigenpost/ui/components/switch'
import { UnavailableIf } from '@eigenpost/ui/components/unavailable'
import { useNotify } from '@eigenpost/ui/lib/notify'
import { usePreferences } from '@/context/preferences-context'
import { useAccounts } from '@/hooks/use-accounts'
import { useFolders } from '@/hooks/use-folders'
import { ApiError } from '@/lib/api'
import type { AccountListItem, Folder } from '@eigenpost/api/types'
import { folderDisplayName, folderRole, sortFolders } from '@/lib/folder-role'
import { requestNotificationPermission, useNotificationPermission } from '@/lib/notification-permission'
import { choice, ON_OFF, type Choice } from '@/lib/preference-choices'
import { usePushDevice } from '@/lib/push'
import { useT } from '@/i18n'
import { folderOrderOf, notifyFoldersOf, preferenceOf } from '@/lib/preferences'

/** The contract's limit on one account's notified folders. */
const MAX_NOTIFY_FOLDERS = 100

/** Folders that only show mail kept in other folders. */
const COLLECTIONS = new Set(['\\all', '\\flagged', '\\important'])

/** Folders whose mail never notifies, and folders that can't hold mail. `rejects` is the
 * server's Rejects folder, which never notifies, as Spam; its report folders never notify either. */
function offered(folder: Folder, rejects: string | null): boolean {
  const attributes = folder.attributes.map((a) => a.toLowerCase())
  if (attributes.some((a) => a === '\\noselect' || a === '\\nonexistent' || COLLECTIONS.has(a))) return false
  const role = folderRole(folder.name, folder.attributes, rejects)
  return role !== 'junk' && role !== 'rejects' && role !== 'reports' && role !== 'trash' && role !== 'sent' && role !== 'drafts' && role !== 'scheduled'
}

function sameFolder(a: string, b: string): boolean {
  return a === b || (a.toUpperCase() === 'INBOX' && b.toUpperCase() === 'INBOX')
}

const DETAILS: ReadonlyArray<Choice<'notifyDetail'>> = [
  choice('full', 'settings.notifications.detail.full'),
  choice('sender', 'settings.notifications.detail.sender'),
  choice('none', 'settings.notifications.detail.none'),
]

export function NotificationSettingsSection() {
  const t = useT()
  const { preferences, setPreference } = usePreferences()
  const enabled = preferenceOf(preferences, 'notifications')
  const sound = preferenceOf(preferences, 'notifySound')
  const system = preferenceOf(preferences, 'notifySystem')
  const banner = preferenceOf(preferences, 'notifyBanner')
  const detail = preferenceOf(preferences, 'notifyDetail')
  const permission = useNotificationPermission()
  const [asking, setAsking] = useState(false)
  const { data: accounts, error: accountsError, refetch: refetchAccounts } = useAccounts()

  async function askPermission() {
    setAsking(true)
    await requestNotificationPermission()
    setAsking(false)
  }

  /** Applies a change; system notifications ask the browser, which nothing else needs. */
  function apply(on: boolean, nextSystem: boolean) {
    if (on !== enabled) setPreference('notifications', on)
    if (nextSystem !== system) setPreference('notifySystem', nextSystem)
    if (on && nextSystem && permission === 'default') void askPermission()
  }

  const systemShown = enabled && system

  return (
    <div className="flex max-w-xl flex-col gap-8">
      <h2 className="text-lg font-semibold">{t('settings.section.notifications')}</h2>
      <DevicePush />
      <ChoiceGroup
        label={t('settings.notifications.newMail.label')}
        description={t('settings.notifications.newMail.description', { brand: brand.name })}
        choices={ON_OFF}
        value={enabled}
        onChange={(on) => apply(on, system)}
      />
      {enabled && (
        <section className="flex flex-col gap-6">
          <h3 className="text-sm font-semibold">{t('settings.notifications.allAccounts')}</h3>
          <div className="flex flex-col gap-2">
            <ChoiceGroup
              label={t('settings.notifications.system.label')}
              description={t('settings.notifications.system.description', { brand: brand.name })}
              choices={ON_OFF}
              value={system}
              disabled={asking}
              onChange={(on) => apply(true, on)}
            />
            {systemShown && permission === 'unsupported' && (
              <p role="status" className="text-sm text-muted-foreground">
                {t('settings.notifications.system.unsupported')}
              </p>
            )}
            {systemShown && permission === 'denied' && (
              <p role="status" className="text-sm text-muted-foreground">
                {t('settings.notifications.system.blocked')}
              </p>
            )}
            {systemShown && permission === 'default' && (
              <div role="status" className="flex items-center gap-2 text-sm text-muted-foreground">
                <span>{t('settings.notifications.system.notAllowed')}</span>
                <Button type="button" variant="outline" size="xs" disabled={asking} onClick={() => void askPermission()}>
                  {t('settings.notifications.system.allow')}
                </Button>
              </div>
            )}
          </div>
          <ChoiceGroup
            label={t('settings.notifications.banner.label')}
            description={t('settings.notifications.banner.description', { brand: brand.name })}
            choices={ON_OFF}
            value={banner}
            onChange={(on) => setPreference('notifyBanner', on)}
          />
          {(system || banner) && (
            <>
              <ChoiceGroup
                label={t('settings.notifications.detail.label')}
                description={t('settings.notifications.detail.description')}
                choices={DETAILS}
                value={detail}
                onChange={(next) => setPreference('notifyDetail', next)}
              />
              <ChoiceGroup
                label={t('settings.notifications.sound.label')}
                description={t('settings.notifications.sound.description')}
                choices={ON_OFF}
                value={sound}
                onChange={(on) => setPreference('notifySound', on)}
              />
            </>
          )}
        </section>
      )}
      {enabled && (
        <section className="flex flex-col gap-6">
          <h3 className="text-sm font-semibold">{t('settings.section.folders')}</h3>
          {accountsError && (
            <LoadError text={t('settings.notifications.accountsLoadFailed')} onRetry={refetchAccounts} />
          )}
          {accounts === null && !accountsError && <Skeleton className="h-24 rounded-lg" />}
          {accounts?.map((account) => (
            <AccountNotifications key={account.id} account={account} />
          ))}
        </section>
      )}
    </div>
  )
}

/** "Notify on this device": push from the server, which also reaches a closed app. */
function DevicePush() {
  const t = useT()
  const id = useId()
  const notify = useNotify()
  const { state, reason, busy, turnOn, turnOff } = usePushDevice()
  const unavailable = state === 'unavailable'

  function change(on: boolean) {
    // A refused permission needs no message: the switch turns unavailable with the reason.
    const work = on ? turnOn() : turnOff()
    work.catch((err: unknown) => {
      console.warn('Changing push on this device failed', err)
      const fallback = on ? t('settings.notifications.device.notTurnedOn') : t('settings.notifications.device.notTurnedOff')
      notify({ tone: 'danger', text: err instanceof ApiError && err.message ? err.message : fallback })
    })
  }

  return (
    <div className="flex flex-col gap-1">
      <div className="flex min-h-8 items-center gap-2 text-sm pointer-coarse:min-h-11">
        <UnavailableIf reason={unavailable ? reason : undefined}>
          <Switch
            id={`${id}-device`}
            checked={state === 'on'}
            // Without a reason the first check is still running.
            disabled={busy || (unavailable && reason === undefined)}
            onCheckedChange={(on) => {
              if (!unavailable) change(on)
            }}
          />
        </UnavailableIf>
        <Label htmlFor={`${id}-device`} className="font-normal">
          {t('settings.notifications.device.label')}
        </Label>
      </div>
      {/* Written out as well as in the tooltip: touch screens, where this matters most (an iPhone
          before installing), never show tooltips. */}
      {unavailable && reason !== undefined && <p className="text-xs text-muted-foreground">{reason}</p>}
    </div>
  )
}

function LoadError({ text, onRetry }: { text: string; onRetry: () => void }) {
  const t = useT()
  return (
    <div role="alert" className="flex items-center gap-2 text-sm text-destructive">
      <span>{text}</span>
      <Button type="button" variant="outline" size="xs" onClick={onRetry}>
        {t('settings.shared.retry')}
      </Button>
    </div>
  )
}

/** One account's folders whose new mail notifies. */
function AccountNotifications({ account }: { account: AccountListItem }) {
  const t = useT()
  const { preferences, setNotifyFolders } = usePreferences()
  const labelId = useId()
  const { data: folders, specialFolders, error, refetch } = useFolders(account.id)
  const notified = notifyFoldersOf(preferences, account.id)
  const rejects = specialFolders?.rejects ?? null
  const choices = folders
    ? sortFolders(
        folders.filter((folder) => offered(folder, rejects)),
        folderOrderOf(preferences, account.id),
      )
    : null
  const isNotified = (name: string) => notified.some((n) => sameFolder(n, name))
  const atLimit = choices !== null && choices.filter((f) => isNotified(f.name)).length >= MAX_NOTIFY_FOLDERS
  const address = account.address ?? account.imapUsername

  function toggle(name: string, on: boolean) {
    if (choices === null) return
    // Built from the folders the server lists now, so a renamed or deleted one drops out.
    const next = choices.map((f) => f.name).filter((n) => (n === name ? on : isNotified(n)))
    const inboxAlone = next.length === 1 && next[0].toUpperCase() === 'INBOX'
    setNotifyFolders(account.id, inboxAlone ? null : next)
  }

  return (
    <div role="group" aria-labelledby={labelId} className="flex min-w-0 flex-col gap-1">
      <span id={labelId} className="truncate text-sm font-medium" title={address}>
        {address}
      </span>
      {choices === null && !error && <Skeleton className="h-16 rounded-md" />}
      {choices === null && error && <LoadError text={t('settings.notifications.foldersLoadFailed')} onRetry={refetch} />}
      {choices !== null && (
        <ul className="flex flex-col">
          {choices.map((folder) => {
            const checked = isNotified(folder.name)
            return (
              <li key={folder.name}>
                <Label className="min-h-8 cursor-pointer font-normal pointer-coarse:min-h-11" title={folder.name}>
                  <Checkbox
                    checked={checked}
                    disabled={!checked && atLimit}
                    onCheckedChange={(on) => toggle(folder.name, on)}
                  />
                  <span className="min-w-0 truncate">
                    {folderDisplayName(folder.name, folderRole(folder.name, folder.attributes))}
                  </span>
                </Label>
              </li>
            )
          })}
        </ul>
      )}
    </div>
  )
}
