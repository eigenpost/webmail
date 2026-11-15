/**
 * Settings → Notifications. On or off, the sound, and for each account the folders whose new
 * mail notifies, all the person's preferences on every device. The browser's own permission is
 * per browser: turning notifications on asks it, and when it refused, one line says so.
 *
 * Each account lists its folders but Spam, Trash, Sent and Drafts; its Inbox is ticked until
 * the person unticks it. A folder renamed or deleted on the server drops out of the choice
 * with the next change.
 */
import { useId, useState } from 'react'
import { ChoiceGroup } from '@/components/preference-choice-group'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Label } from '@/components/ui/label'
import { Skeleton } from '@/components/ui/skeleton'
import { usePreferences } from '@/context/preferences-context'
import { useAccounts } from '@/hooks/use-accounts'
import { useFolders } from '@/hooks/use-folders'
import type { AccountListItem, Folder } from '@/lib/api-types'
import { folderDisplayName, folderRole, sortFolders } from '@/lib/folder-role'
import { requestNotificationPermission, useNotificationPermission } from '@/lib/notification-permission'
import { ON_OFF } from '@/lib/preference-choices'
import {
  folderOrderOf,
  notifyDetailOf,
  notifyFoldersOf,
  notifyStyleOf,
  preferenceOf,
  type NotifyDetail,
  type NotifyStyle,
} from '@/lib/preferences'

/** The contract's limit on one account's notified folders. */
const MAX_NOTIFY_FOLDERS = 100

/** Folders whose mail never notifies, and folders that can't hold mail. */
function offered(folder: Folder): boolean {
  if (folder.attributes.some((a) => a === '\\Noselect' || a === '\\NonExistent')) return false
  const role = folderRole(folder.name, folder.attributes)
  return role !== 'junk' && role !== 'trash' && role !== 'sent' && role !== 'drafts'
}

function sameFolder(a: string, b: string): boolean {
  return a === b || (a.toUpperCase() === 'INBOX' && b.toUpperCase() === 'INBOX')
}

export function NotificationSettingsSection() {
  const { preferences, setPreference } = usePreferences()
  const enabled = preferenceOf(preferences, 'notifications')
  const sound = preferenceOf(preferences, 'notifySound')
  const permission = useNotificationPermission()
  const [asking, setAsking] = useState(false)
  const { data: accounts, error: accountsError } = useAccounts()

  async function turnOn() {
    setAsking(true)
    const answer = await requestNotificationPermission()
    setAsking(false)
    if (answer === 'granted') setPreference('notifications', true)
  }

  return (
    <div className="flex max-w-xl flex-col gap-6">
      <h2 className="text-lg font-semibold">Notifications</h2>
      <div className="flex flex-col gap-2">
        <ChoiceGroup
          label="New mail notifications"
          description="A notification when new mail arrives."
          choices={ON_OFF}
          value={enabled}
          disabled={permission === 'unsupported' || asking}
          onChange={(on) => {
            if (on === enabled) return
            if (!on) setPreference('notifications', false)
            else if (permission === 'granted') setPreference('notifications', true)
            else void turnOn()
          }}
        />
        {permission === 'unsupported' && <p className="text-sm text-muted-foreground">Not supported by this browser</p>}
        {permission === 'denied' && (
          <p role="status" className="text-sm text-muted-foreground">
            Blocked in this browser's settings
          </p>
        )}
        {enabled && permission === 'default' && (
          <div className="flex items-center gap-2 text-sm text-muted-foreground">
            <span>Not allowed in this browser</span>
            <Button type="button" variant="outline" size="xs" disabled={asking} onClick={() => void turnOn()}>
              Allow
            </Button>
          </div>
        )}
      </div>
      <ChoiceGroup
        label="Sound"
        description="A short sound with each notification."
        choices={ON_OFF}
        value={sound}
        disabled={!enabled}
        onChange={(on) => setPreference('notifySound', on)}
      />
      {enabled && (
        <div className="flex flex-col gap-6">
          {accountsError && <p className="text-sm text-destructive">Couldn't load accounts</p>}
          {accounts === null && !accountsError && <Skeleton className="h-24 rounded-lg" />}
          {accounts?.map((account) => (
            <AccountNotifications key={account.id} account={account} />
          ))}
        </div>
      )}
    </div>
  )
}

const STYLES: ReadonlyArray<{ value: NotifyStyle; label: string }> = [
  { value: 'system', label: 'System notification' },
  { value: 'banner', label: 'In-app banner' },
  { value: 'both', label: 'Both' },
  { value: 'badge', label: 'Badge only' },
]

const DETAILS: ReadonlyArray<{ value: NotifyDetail; label: string }> = [
  { value: 'full', label: 'Sender and subject' },
  { value: 'sender', label: 'Sender only' },
  { value: 'none', label: '"New mail"' },
]

/** One account's choices: how its mail shows, what it names, and which folders notify. */
function AccountNotifications({ account }: { account: AccountListItem }) {
  const { preferences, setNotifyFolders, setNotifyChoice } = usePreferences()
  const style = notifyStyleOf(preferences, account.id)
  const detail = notifyDetailOf(preferences, account.id)
  const headingId = useId()
  const foldersLabelId = useId()
  const { data: folders, error } = useFolders(account.id)
  const notified = notifyFoldersOf(preferences, account.id)
  const choices = folders ? sortFolders(folders.filter(offered), folderOrderOf(preferences, account.id)) : null
  const isNotified = (name: string) => notified.some((n) => sameFolder(n, name))
  const atLimit = choices !== null && choices.filter((f) => isNotified(f.name)).length >= MAX_NOTIFY_FOLDERS

  function toggle(name: string, on: boolean) {
    if (choices === null) return
    // Built from the folders the server lists now, so a renamed or deleted one drops out.
    const next = choices.map((f) => f.name).filter((n) => (n === name ? on : isNotified(n)))
    const inboxAlone = next.length === 1 && next[0].toUpperCase() === 'INBOX'
    setNotifyFolders(account.id, inboxAlone ? null : next)
  }

  return (
    <section aria-labelledby={headingId} className="flex min-w-0 flex-col gap-4 border-t pt-4">
      <h3 id={headingId} className="truncate text-sm font-semibold">
        {account.address ?? account.imapUsername}
      </h3>
      <ChoiceGroup
        label="Style"
        choices={STYLES}
        value={style}
        onChange={(next) => setNotifyChoice(account.id, { style: next === 'system' ? null : next })}
      />
      <ChoiceGroup
        label="Show"
        choices={DETAILS}
        value={detail}
        disabled={style === 'badge'}
        onChange={(next) => setNotifyChoice(account.id, { detail: next === 'full' ? null : next })}
      />
      <div className="flex flex-col gap-1">
        <span id={foldersLabelId} className="text-sm font-medium">
          Folders
        </span>
        {choices === null && !error && <Skeleton className="h-16 rounded-md" />}
        {choices === null && error && <p className="text-sm text-destructive">Couldn't load folders</p>}
        {choices !== null && (
          <ul aria-labelledby={foldersLabelId} className="flex flex-col">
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
    </section>
  )
}
