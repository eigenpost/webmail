/**
 * Settings → Notifications. First whether this device gets pushes from the server while Eigenpost is
 * closed; then, for every account alike, on or off, how new mail shows, what it names and the sound;
 * then a row per account leading to the folders whose new mail notifies (each account's own page).
 * All of it but the first follows the person to every device.
 *
 * Only a system notification needs the browser's permission, which is per browser: turning on
 * with system notifications on, or turning them on, asks for it. A refusal leaves notifications on
 * (the banner and the tab count need nothing) and the row says where to allow them.
 */
import { brand } from '@eigenpost/session/brand'
import { useId, useState } from 'react'
import { Button } from '@eigenpost/ui/components/button'
import { Skeleton } from '@eigenpost/ui/components/skeleton'
import { Switch } from '@eigenpost/ui/components/switch'
import { useNotify } from '@eigenpost/ui/lib/notify'
import { ChoiceRow, LinkRow, SettingRow, SettingsGroup, SettingsPage, SwitchRow } from '@/components/settings/rows'
import { usePreferences } from '@/context/preferences-context'
import { useAccounts } from '@/hooks/use-accounts'
import { accountAddress } from '@/lib/account-address'
import { ApiError } from '@/lib/api'
import { folderDisplayName, folderRole } from '@/lib/folder-role'
import { requestNotificationPermission, useNotificationPermission } from '@/lib/notification-permission'
import { choice, type Choice } from '@/lib/preference-choices'
import { notifyFoldersOf, preferenceOf } from '@/lib/preferences'
import { usePushDevice } from '@/lib/push'
import { accountPath, SETTINGS } from '@/lib/settings-index'
import { useT, type Translate } from '@/i18n'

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
  const systemId = useId()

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
  const systemStatus =
    systemShown && permission === 'unsupported'
      ? t('settings.notifications.system.unsupported')
      : systemShown && permission === 'denied'
        ? t('settings.notifications.system.blocked')
        : systemShown && permission === 'default'
          ? t('settings.notifications.system.notAllowed')
          : t('settings.notifications.system.description', { brand: brand.name })
  // Everything below the first switch depends on it, and what a notification names and sounds like
  // only matters when one can show; each says which. A switch that can't apply shows off.
  const offReason = enabled ? undefined : t('settings.notifications.needsNewMail')
  const showReason = enabled && !system && !banner ? t('settings.notifications.needsShown') : undefined

  return (
    <SettingsPage title={t('settings.section.notifications')}>
      <SettingsGroup title={t('settings.notifications.thisDevice')}>
        <DevicePush />
      </SettingsGroup>

      <SettingsGroup title={t('settings.notifications.allAccounts')}>
        <SwitchRow
          anchor="notifyNewMail"
          label={t(SETTINGS.notifyNewMail.label)}
          checked={enabled}
          onChange={(on) => apply(on, system)}
        />
      </SettingsGroup>

      {/* Said once for the group rather than under each row: all of it waits on the switch above. */}
      <SettingsGroup
        title={t('settings.notifications.howShown')}
        actions={offReason !== undefined && <p className="text-xs text-muted-foreground">{offReason}</p>}
      >
        <SettingRow
          anchor="notifySystem"
          label={t(SETTINGS.notifySystem.label)}
          htmlFor={systemId}
          description={<span role="status">{systemStatus}</span>}
          descriptionId={`${systemId}-description`}
          wrap={false}
        >
          {systemShown && permission === 'default' && (
            <Button type="button" variant="outline" size="sm" disabled={asking} onClick={() => void askPermission()}>
              {t('settings.notifications.system.allow')}
            </Button>
          )}
          <Switch
            id={systemId}
            checked={enabled && system}
            disabled={!enabled || asking}
            aria-describedby={`${systemId}-description`}
            onCheckedChange={(on) => apply(true, on)}
          />
        </SettingRow>
        <SwitchRow
          anchor="notifyBanner"
          label={t(SETTINGS.notifyBanner.label)}
          description={t('settings.notifications.banner.description', { brand: brand.name })}
          checked={enabled && banner}
          disabled={!enabled}
          onChange={(on) => setPreference('notifyBanner', on)}
        />
        <ChoiceRow
          anchor="notifyDetail"
          label={t(SETTINGS.notifyDetail.label)}
          description={t('settings.notifications.detail.description')}
          choices={DETAILS}
          value={detail}
          disabled={!enabled}
          reason={showReason}
          onChange={(next) => setPreference('notifyDetail', next)}
        />
        <SwitchRow
          anchor="notifySound"
          label={t(SETTINGS.notifySound.label)}
          description={t('settings.notifications.sound.description')}
          checked={enabled && sound && showReason === undefined}
          disabled={!enabled}
          reason={showReason}
          onChange={(on) => setPreference('notifySound', on)}
        />
      </SettingsGroup>

      <SettingsGroup title={t('settings.accounts.notifyFolders')}>
        {accounts === null && accountsError !== null && (
          <div role="alert" className="flex flex-wrap items-center gap-2 px-4 py-3 text-sm text-destructive">
            <span>{t('settings.notifications.accountsLoadFailed')}</span>
            <Button type="button" variant="outline" size="xs" onClick={refetchAccounts}>
              {t('settings.shared.retry')}
            </Button>
          </div>
        )}
        {accounts === null && accountsError === null && (
          <div className="p-4">
            <Skeleton className="h-8 rounded-lg" />
          </div>
        )}
        {accounts?.map((account) => (
          <LinkRow
            key={account.id}
            to={accountPath(account.id, 'notifications')}
            label={accountAddress(account)}
            value={enabled ? notifiedText(notifyFoldersOf(preferences, account.id), t) : t('settings.accounts.notificationsAreOff')}
          />
        ))}
      </SettingsGroup>
    </SettingsPage>
  )
}

/** "Inbox", or how many folders notify. */
function notifiedText(names: readonly string[], t: Translate): string {
  if (names.length === 1) return folderDisplayName(names[0], folderRole(names[0], []))
  return t('settings.notifications.folderCount', { count: names.length })
}

/** "Notify on this device": push from the server, which also reaches a closed app. */
function DevicePush() {
  const t = useT()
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
    <SwitchRow
      anchor="notifyDevice"
      label={t(SETTINGS.notifyDevice.label)}
      checked={state === 'on'}
      // Without a reason the first check is still running.
      disabled={busy || (unavailable && reason === undefined)}
      // The reason is written out as well as on the switch: touch screens, where this matters most
      // (an iPhone before installing), never show tooltips.
      reason={unavailable ? reason : undefined}
      onChange={change}
    />
  )
}
