/**
 * `FolderSettingsSection` is the Folders section of `/settings` (`settings-view.tsx`)
 * — full folder management (create/rename/delete/subscribe/unsubscribe), following the
 * exact list-with-actions-and-dialogs pattern `account-settings-section.tsx` already
 * established for this page: a header, loading skeletons, an error banner, a `<ul>` of
 * rows, an "Add X" button, and dialogs for the create/rename flows. A failed
 * subscribe/unsubscribe has no dialog to sit in, so it goes to the bottom message;
 * create/rename/delete failures stay in their dialogs.
 *
 * These controls were first put into the icon-only sidebar rail (`folder-list.tsx`) via a hover-revealed
 * per-folder context menu — that placement was rejected as too confusing for a rail
 * meant only for folder *selection*, and `folder-list.tsx` has been reverted back to
 * read-only. Management lives here instead: folder names as readable text, each row's
 * actions behind an always-visible menu button, not hidden behind hover, on the app's default shadcn tokens
 * (DESIGN.md) with the same visual density as the Accounts section beside it.
 *
 * The account is picked here: the shown mailbox's account, else the primary,
 * changeable with the picker without touching the mailbox's `activeAccountId`.
 *
 * Fetches its own live `useFolders(accountId)` rather than reaching into
 * `App.tsx`'s shared call: this settings route is a separate render tree from the
 * mailbox shell (`use-folders.ts`'s "one shared call" rationale is about the mailbox
 * shell's own siblings needing to observe each other's `refetch()`, not about every
 * consumer app-wide) — `account-settings-section.tsx` similarly makes its own
 * independent `useAccounts()` call rather than sharing the mailbox shell's.
 *
 * System folders: Inbox, Sent, Drafts, Trash, Junk and Archive (by
 * `folderRole`, plus the account's `specialFolders.trash`/`.archive`) can't be renamed or
 * deleted, so their rows don't offer those. Any other folder the backend still protects surfaces
 * its `409 protected_folder` rejection verbatim.
 *
 * The loading skeleton shows as many rows as the account had last time (this page load),
 * else a fixed six, so the rows don't jump when the list arrives.
 *
 * "Add folder" always creates a top-level folder (no parent picker): a second `Select`
 * for a rarely-used case would add a step to the common one, and this is a management
 * view a person visits occasionally, not a high-frequency action worth the extra
 * control. `useFolderActions.createFolder`'s `parent` argument still accepts a nested
 * parent, so a parent picker can be added here later without any hook/API change.
 *
 * Every folder, system ones included, shows its message count, and its menu offers the
 * same actions as its right-click: "Delete all…" ("Empty…" in Trash and Spam) among them,
 * disabled while it holds no messages; it opens `DeleteAllDialog`.
 *
 * Rows show `folderDisplayName` ("INBOX" → "Inbox"); the server name stays the key, the
 * row's `title` and the rename field's starting value, since rename takes a server name.
 *
 * The subscribed toggle reflects `folder.attributes` for `\Subscribed` (RFC 5258).
 * Servers without LIST-EXTENDED (e.g. the dev Greenmail) never report it; the folders
 * reply then says `subscriptionKnown: false` and no toggles are shown, since every one
 * would wrongly read "off".
 */
import { Fragment, useEffect, useId, useRef, useState } from 'react'
import { MoreHorizontalIcon } from 'lucide-react'
import { Button } from '@eigenpost/ui/components/button'
import { ActionMenu, type MenuAction } from '@/components/action-menu'
import { ActionSheet } from '@/components/action-sheet'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuSub,
  DropdownMenuSubContent,
  DropdownMenuSubTrigger,
  DropdownMenuTrigger,
} from '@eigenpost/ui/components/dropdown-menu'
import { folderLabel, folderMenuGroups, isSystemFolder, useFolderDialogs } from '@/components/folder-dialogs'
import { Label } from '@eigenpost/ui/components/label'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@eigenpost/ui/components/select'
import { Skeleton } from '@eigenpost/ui/components/skeleton'
import { Switch } from '@eigenpost/ui/components/switch'
import { useNotify } from '@eigenpost/ui/lib/notify'
import { useAccounts } from '@/hooks/use-accounts'
import { useFolderActions } from '@/hooks/use-folder-actions'
import { useFolders } from '@/hooks/use-folders'
import { useMarkAllRead } from '@/hooks/use-mark-all-read'
import { useSession } from '@/hooks/use-session'
import { ApiError } from '@/lib/api'
import { formatMessages } from '@/lib/format-count'
import type { AccountListItem } from '@eigenpost/api/types'
import { useTouch } from '@eigenpost/ui/hooks/use-touch'
import { useT } from '@/i18n'

/** IMAP LIST-EXTENDED's subscription marker (RFC 5258) — see this file's top comment
 * for the known gap on servers that never report it. */
const SUBSCRIBED_ATTRIBUTE = '\\Subscribed'

/** Rows each account's list had when last shown, for the skeleton. */
const lastFolderCount = new Map<string, number>()

const DEFAULT_SKELETON_ROWS = 6

function accountLabel(account: AccountListItem): string {
  return account.address ?? account.imapUsername
}

export function FolderSettingsSection() {
  const t = useT()
  const { activeAccountId } = useSession()
  const { data: accounts, error: accountsError } = useAccounts()
  // The person's own choice in the picker; until then (or once that account is gone)
  // the shown mailbox's account, else the primary.
  const [pickedAccountId, setPickedAccountId] = useState<string | null>(null)
  const accountId =
    (pickedAccountId !== null && accounts?.some((a) => a.id === pickedAccountId) ? pickedAccountId : null) ??
    activeAccountId ??
    accounts?.find((a) => a.isPrimary)?.id ??
    accounts?.[0]?.id ??
    ''
  const {
    data: folders,
    specialFolders,
    subscriptionKnown,
    error,
    loading,
    refetch,
  } = useFolders(accountId)
  const actions = useFolderActions(accountId, refetch)
  const markAllRead = useMarkAllRead({ accountId, onChanged: refetch })
  useEffect(() => {
    if (folders && accountId) lastFolderCount.set(accountId, folders.length)
  }, [folders, accountId])
  const skeletonRows = lastFolderCount.get(accountId) || DEFAULT_SKELETON_ROWS
  const formId = useId()
  const notify = useNotify()
  const addFolderRef = useRef<HTMLButtonElement>(null)

  const dialogs = useFolderDialogs({
    accountId,
    folders,
    specialFolders,
    actions,
    refetch,
    focusAfterDeleted: addFolderRef,
  })

  async function handleSubscribedChange(name: string, subscribed: boolean) {
    const startedAt = Date.now()
    const outcome = await (subscribed ? actions.subscribeFolder(name) : actions.unsubscribeFolder(name))
    if (outcome.ok) return
    const { error: err } = outcome
    notify({
      tone: 'danger',
      text: err instanceof ApiError && err.message ? err.message : t('settings.shared.somethingWrong'),
      startedAt,
    })
  }

  return (
    <div className="flex flex-col gap-4">
      <header>
        <h2 className="text-lg font-semibold">{t('settings.section.folders')}</h2>
      </header>

      {accounts && accounts.length > 0 && (
        <div className="flex max-w-2xl flex-col gap-1.5">
          <Label htmlFor={`${formId}-account`}>{t('settings.shared.account')}</Label>
          <Select
            value={accountId}
            onValueChange={(value) => {
              if (value) setPickedAccountId(value)
            }}
            items={accounts.map((account) => ({ value: account.id, label: accountLabel(account) }))}
          >
            <SelectTrigger id={`${formId}-account`} className="w-full">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {accounts.map((account) => (
                <SelectItem key={account.id} value={account.id}>
                  <span className="truncate">{accountLabel(account)}</span>
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>
      )}

      {!accountId && accountsError && (
        <div role="alert" className="rounded-lg bg-destructive/10 p-3 text-sm text-destructive">
          {accountsError.message}
        </div>
      )}

      {accountId && (
        <>
          {loading && (
            <div className="flex max-w-2xl flex-col gap-1" role="status">
              <span className="sr-only">{t('settings.folders.loading')}</span>
              {Array.from({ length: skeletonRows }).map((_, i) => (
                <Skeleton key={i} className="h-11 rounded-lg" />
              ))}
            </div>
          )}

          {error && !loading && (
            <div role="alert" className="rounded-lg bg-destructive/10 p-3 text-sm text-destructive">
              {error.message}
            </div>
          )}

          {folders && !loading && (
            <ul className="flex max-w-2xl flex-col divide-y rounded-lg border">
              {folders.map((folder, index) => {
                const systemFolder = isSystemFolder(folder, specialFolders)
                const isSubscribed = folder.attributes.includes(SUBSCRIBED_ATTRIBUTE)
                const rowPending = actions.state.status === 'pending' && actions.state.folder === folder.name
                // Ids from the row's index: a folder name may hold spaces, which would split
                // the aria-labelledby list.
                const switchId = `${formId}-subscribed-${index}`
                const nameId = `${formId}-folder-${index}`
                const subscribedLabelId = `${switchId}-label`
                const label = folderLabel(folder)
                const groups = folderMenuGroups(folder, specialFolders, dialogs, rowPending, {
                  markAllRead: (target) => void markAllRead(target),
                })

                return (
                  <ActionMenu key={folder.name} groups={groups}>
                  <li
                    className="grid min-h-11 grid-cols-[minmax(0,1fr)_auto] items-center gap-x-3 gap-y-2 px-3 py-1.5 text-sm transition-colors first:rounded-t-lg last:rounded-b-lg hover:bg-muted/40 sm:flex"
                  >
                    <div className="flex min-w-0 flex-col sm:contents">
                      <span id={nameId} className="min-w-0 truncate sm:flex-1" title={folder.name}>
                        {label}
                      </span>
                      <span className="shrink-0 text-xs whitespace-nowrap text-muted-foreground tabular-nums sm:min-w-24 sm:text-end">
                        {formatMessages(folder.exists)}
                      </span>
                    </div>

                    {subscriptionKnown && !systemFolder && (
                      <div className="flex shrink-0 items-center gap-1.5 max-sm:col-span-2 max-sm:row-start-2">
                        <Switch
                          id={switchId}
                          size="sm"
                          checked={isSubscribed}
                          disabled={rowPending}
                          // Named "<folder> Subscribed": without this every row's switch is
                          // just "Subscribed" (Base UI links the visible label by itself, and
                          // that link overrides an aria-label). Clicking the label still toggles.
                          aria-labelledby={`${nameId} ${subscribedLabelId}`}
                          onCheckedChange={(checked) => void handleSubscribedChange(folder.name, checked)}
                        />
                        <Label id={subscribedLabelId} htmlFor={switchId} className="font-normal text-muted-foreground">
                          {t('settings.folders.subscribed')}
                        </Label>
                      </div>
                    )}

                    <FolderRowMenu label={label} groups={groups} />
                  </li>
                  </ActionMenu>
                )
              })}
              {folders.length === 0 && <li className="text-sm text-muted-foreground">{t('settings.folders.none')}</li>}
            </ul>
          )}

          <Button ref={addFolderRef} type="button" variant="outline" onClick={dialogs.create} className="self-start">
            {t('settings.folders.new')}
          </Button>
        </>
      )}


      {dialogs.dialogs}
    </div>
  )
}

/** A row's actions behind one button, so Delete all never stands alone as the row's only
 * visible control: a sheet for a finger, a dropdown for a mouse. */
function FolderRowMenu({ label, groups }: { label: string; groups: MenuAction[][] }) {
  const t = useT()
  const touch = useTouch()
  const [sheetOpen, setSheetOpen] = useState(false)
  const shown = groups.filter((group) => group.length > 0)
  const name = t('shell.folderList.moreActions', { folder: label })
  if (touch) {
    return (
      <>
        <Button
          type="button"
          variant="ghost"
          size="icon"
          aria-label={name}
          aria-haspopup="dialog"
          className="shrink-0 text-muted-foreground"
          onClick={() => setSheetOpen(true)}
        >
          <MoreHorizontalIcon />
        </Button>
        <ActionSheet open={sheetOpen} onOpenChange={setSheetOpen} groups={shown} title={label} />
      </>
    )
  }
  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        render={
          <Button type="button" variant="ghost" size="icon" aria-label={name} className="shrink-0 text-muted-foreground">
            <MoreHorizontalIcon />
          </Button>
        }
      />
      <DropdownMenuContent align="end" className="w-auto">
        {shown.map((group, index) => (
          <Fragment key={group[0].id}>
            {index > 0 && <DropdownMenuSeparator />}
            {group.map((action) =>
              action.submenu ? (
                <DropdownMenuSub key={action.id}>
                  <DropdownMenuSubTrigger disabled={action.disabled}>
                    {action.icon}
                    {action.label}
                  </DropdownMenuSubTrigger>
                  <DropdownMenuSubContent className="max-h-80">
                    {action.submenu.map((entry) => (
                      <DropdownMenuItem key={entry.id} onClick={entry.run}>
                        {entry.label}
                      </DropdownMenuItem>
                    ))}
                  </DropdownMenuSubContent>
                </DropdownMenuSub>
              ) : (
                <DropdownMenuItem
                  key={action.id}
                  disabled={action.disabled}
                  variant={action.destructive ? 'destructive' : 'default'}
                  onClick={action.run}
                >
                  {action.icon}
                  {action.label}
                </DropdownMenuItem>
              ),
            )}
          </Fragment>
        ))}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}
