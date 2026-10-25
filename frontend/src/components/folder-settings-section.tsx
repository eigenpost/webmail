/**
 * `FolderSettingsSection` is the Folders section of `/settings` (`settings-view.tsx`)
 * — full folder management (create/rename/delete/subscribe/unsubscribe), following the
 * exact list-with-actions-and-dialogs pattern `account-settings-section.tsx` already
 * established for this page: a header, loading skeletons, an error banner, a `<ul>` of
 * rows, an "Add X" button, and dialogs for the create/rename flows. A failed
 * subscribe/unsubscribe has no dialog to sit in, so it goes to the bottom message
 * (spec 014); create/rename/delete failures stay in their dialogs.
 *
 * User Story 3 (specs/006-search-and-folder-management-frontend) originally put these
 * controls into the icon-only sidebar rail (`folder-list.tsx`) via a hover-revealed
 * per-folder context menu — that placement was rejected as too confusing for a rail
 * meant only for folder *selection*, and `folder-list.tsx` has been reverted back to
 * read-only. Management lives here instead: folder names as readable text, actions as
 * always-visible buttons, not hidden behind hover, on the app's default shadcn tokens
 * (DESIGN.md) with the same visual density as the Accounts section beside it.
 *
 * The account is picked here (spec 020): the shown mailbox's account, else the primary,
 * changeable with the picker without touching the mailbox's `activeAccountId`.
 *
 * Fetches its own live `useFolders(accountId)` rather than reaching into
 * `App.tsx`'s shared call: this settings route is a separate render tree from the
 * mailbox shell (`use-folders.ts`'s "one shared call" rationale is about the mailbox
 * shell's own siblings needing to observe each other's `refetch()`, not about every
 * consumer app-wide) — `account-settings-section.tsx` similarly makes its own
 * independent `useAccounts()` call rather than sharing the mailbox shell's.
 *
 * Protected-folder derivation (research.md §3): rename/delete are proactively disabled
 * only for INBOX (by name) and `specialFolders.trash`/`.archive` — not a full
 * reimplementation of the backend's name-fallback list (spec.md's Assumptions rule
 * that out explicitly). Any other folder the backend still protects surfaces its
 * `409 protected_folder` rejection verbatim (FR-009/FR-012) instead of the frontend
 * guessing wrong and hiding a legitimate action.
 *
 * "Add folder" always creates a top-level folder (no parent picker): a second `Select`
 * for a rarely-used case would add a step to the common one, and this is a management
 * view a person visits occasionally, not a high-frequency action worth the extra
 * control. `useFolderActions.createFolder`'s `parent` argument still accepts a nested
 * parent, so a parent picker can be added here later without any hook/API change.
 *
 * Rows show `folderDisplayName` ("INBOX" → "Inbox"); the server name stays the key, the
 * row's `title` and the rename field's starting value, since rename takes a server name.
 *
 * The subscribed toggle reflects `folder.attributes` for `\Subscribed` (RFC 5258).
 * Servers without LIST-EXTENDED (e.g. the dev Greenmail) never report it; the folders
 * reply then says `subscriptionKnown: false` and no toggles are shown, since every one
 * would wrongly read "off" (spec 020).
 */
import { useId, useState, type FormEvent } from 'react'
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Skeleton } from '@/components/ui/skeleton'
import { Switch } from '@/components/ui/switch'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'
import { useNotify } from '@/context/notify-context'
import { useAccounts } from '@/hooks/use-accounts'
import { useFolderActions } from '@/hooks/use-folder-actions'
import { useFolders } from '@/hooks/use-folders'
import { useSession } from '@/hooks/use-session'
import { ApiError } from '@/lib/api'
import { folderDisplayName, folderRole } from '@/lib/folder-role'
import type { AccountListItem, Folder, SpecialFolders } from '@/lib/api-types'

/** IMAP LIST-EXTENDED's subscription marker (RFC 5258) — see this file's top comment
 * for the known gap on servers that never report it. */
const SUBSCRIBED_ATTRIBUTE = '\\Subscribed'

/** research.md §3 — see this file's top comment for why this is deliberately not a
 * full reimplementation of the backend's name-fallback list. */
function isProtectedFolder(name: string, specialFolders: SpecialFolders | null): boolean {
  if (name.toLowerCase() === 'inbox') return true
  if (!specialFolders) return false
  return name === specialFolders.trash || name === specialFolders.archive
}

function displayName(folder: Folder): string {
  return folderDisplayName(folder.name, folderRole(folder.name, folder.attributes))
}

function accountLabel(account: AccountListItem): string {
  return account.address ?? account.imapUsername
}

export function FolderSettingsSection() {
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
  const formId = useId()
  const notify = useNotify()

  const [addOpen, setAddOpen] = useState(false)
  const [newFolderName, setNewFolderName] = useState('')
  const [renameTarget, setRenameTarget] = useState<string | null>(null)
  const [renameValue, setRenameValue] = useState('')
  const [deleteTarget, setDeleteTarget] = useState<string | null>(null)
  const deleteFolderEntry = folders?.find((folder) => folder.name === deleteTarget)
  const deleteLabel = deleteFolderEntry ? displayName(deleteFolderEntry) : deleteTarget

  function closeAddDialog(open: boolean) {
    setAddOpen(open)
    if (!open) {
      setNewFolderName('')
      actions.reset()
    }
  }

  async function handleCreateSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const outcome = await actions.createFolder('', newFolderName.trim())
    if (outcome.ok) closeAddDialog(false)
  }

  function openRenameDialog(folder: Folder) {
    actions.reset()
    setRenameTarget(folder.name)
    setRenameValue(folder.name)
  }

  function closeRenameDialog(open: boolean) {
    if (!open) {
      setRenameTarget(null)
      setRenameValue('')
      actions.reset()
    }
  }

  async function handleRenameSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (renameTarget === null) return
    const outcome = await actions.renameFolder(renameTarget, renameValue.trim())
    if (outcome.ok) closeRenameDialog(false)
  }

  function closeDeleteDialog(open: boolean) {
    if (!open) {
      setDeleteTarget(null)
      actions.reset()
    }
  }

  async function handleDeleteConfirm() {
    if (deleteTarget === null) return
    const outcome = await actions.deleteFolder(deleteTarget)
    if (outcome.ok) closeDeleteDialog(false)
  }

  async function handleSubscribedChange(name: string, subscribed: boolean) {
    const startedAt = Date.now()
    const outcome = await (subscribed ? actions.subscribeFolder(name) : actions.unsubscribeFolder(name))
    if (outcome.ok) return
    const { error: err } = outcome
    notify({
      tone: 'danger',
      text: err instanceof ApiError && err.message ? err.message : 'Something went wrong',
      startedAt,
    })
  }

  const createPending = actions.state.status === 'pending' && actions.state.kind === 'create'
  const createError =
    actions.state.status === 'error' && actions.state.kind === 'create' ? actions.state.message : null

  const renamePending =
    actions.state.status === 'pending' && actions.state.kind === 'rename' && actions.state.folder === renameTarget
  const renameError =
    actions.state.status === 'error' && actions.state.kind === 'rename' && actions.state.folder === renameTarget
      ? actions.state.message
      : null

  const deletePending =
    actions.state.status === 'pending' && actions.state.kind === 'delete' && actions.state.folder === deleteTarget
  const deleteError =
    actions.state.status === 'error' && actions.state.kind === 'delete' && actions.state.folder === deleteTarget
      ? actions.state.message
      : null

  return (
    <div className="flex flex-col gap-4">
      <header>
        <h2 className="text-lg font-semibold">Folders</h2>
      </header>

      {accounts && accounts.length > 0 && (
        <div className="flex max-w-lg flex-col gap-1.5">
          <Label htmlFor={`${formId}-account`}>Account</Label>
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
            <div className="flex max-w-lg flex-col gap-1" role="status">
              <span className="sr-only">Loading folders…</span>
              {Array.from({ length: 4 }).map((_, i) => (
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
            <ul className="flex max-w-lg flex-col gap-1">
              {folders.map((folder, index) => {
                const protectedFolder = isProtectedFolder(folder.name, specialFolders)
                const isSubscribed = folder.attributes.includes(SUBSCRIBED_ATTRIBUTE)
                const rowPending = actions.state.status === 'pending' && actions.state.folder === folder.name
                // Ids from the row's index: a folder name may hold spaces, which would split
                // the aria-labelledby list.
                const switchId = `${formId}-subscribed-${index}`
                const nameId = `${formId}-folder-${index}`
                const subscribedLabelId = `${switchId}-label`
                const label = displayName(folder)

                return (
                  <li key={folder.name} className="flex flex-wrap items-center gap-x-3 gap-y-2 rounded-lg border p-3 text-sm sm:flex-nowrap">
                    <span id={nameId} className="w-full min-w-0 truncate sm:w-auto sm:flex-1" title={folder.name}>
                      {label}
                    </span>

                    {subscriptionKnown && (
                      <div className="flex shrink-0 items-center gap-1.5">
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
                          Subscribed
                        </Label>
                      </div>
                    )}

                    {/* Same per-row accessible-name reasoning as the switch above:
                    "Rename"/"Delete" alone would repeat identically down the list. */}
                    {protectedFolder ? (
                      <Tooltip>
                        <TooltipTrigger
                          render={
                            <Button
                              type="button"
                              variant="ghost"
                              size="sm"
                              disabled
                              aria-label={`Rename ${label}`}
                            />
                          }
                        >
                          Rename
                        </TooltipTrigger>
                        <TooltipContent>This is a protected folder and can&apos;t be renamed.</TooltipContent>
                      </Tooltip>
                    ) : (
                      <Button
                        type="button"
                        variant="ghost"
                        size="sm"
                        onClick={() => openRenameDialog(folder)}
                        disabled={rowPending}
                        aria-label={`Rename ${label}`}
                      >
                        Rename
                      </Button>
                    )}

                    {protectedFolder ? (
                      <Tooltip>
                        <TooltipTrigger
                          render={
                            <Button
                              type="button"
                              variant="ghost"
                              size="sm"
                              disabled
                              aria-label={`Delete ${label}`}
                            />
                          }
                        >
                          Delete
                        </TooltipTrigger>
                        <TooltipContent>This is a protected folder and can&apos;t be deleted.</TooltipContent>
                      </Tooltip>
                    ) : (
                      <Button
                        type="button"
                        variant="ghost"
                        size="sm"
                        onClick={() => setDeleteTarget(folder.name)}
                        disabled={rowPending}
                        aria-label={`Delete ${label}`}
                      >
                        Delete
                      </Button>
                    )}
                  </li>
                )
              })}
              {folders.length === 0 && <li className="text-sm text-muted-foreground">No folders yet.</li>}
            </ul>
          )}

          <Button type="button" variant="outline" onClick={() => setAddOpen(true)} className="self-start">
            Add folder
          </Button>
        </>
      )}

      <Dialog open={addOpen} onOpenChange={closeAddDialog}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>Add folder</DialogTitle>
          </DialogHeader>
          {createError && (
            <div role="alert" className="rounded-lg bg-destructive/10 p-3 text-sm text-destructive">
              {createError}
            </div>
          )}
          <form
            id={`${formId}-create`}
            className="flex flex-col gap-4"
            onSubmit={(event) => void handleCreateSubmit(event)}
          >
            <div className="flex flex-col gap-1.5">
              <Label htmlFor={`${formId}-create-name`}>Name</Label>
              <Input
                id={`${formId}-create-name`}
                required
                autoFocus
                value={newFolderName}
                onChange={(event) => setNewFolderName(event.target.value)}
                disabled={createPending}
              />
            </div>
          </form>
          <DialogFooter>
            <Button type="submit" form={`${formId}-create`} disabled={createPending}>
              {createPending ? 'Creating…' : 'Create folder'}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog open={renameTarget !== null} onOpenChange={closeRenameDialog}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>Rename folder</DialogTitle>
          </DialogHeader>
          {renameError && (
            <div role="alert" className="rounded-lg bg-destructive/10 p-3 text-sm text-destructive">
              {renameError}
            </div>
          )}
          <form
            id={`${formId}-rename`}
            className="flex flex-col gap-4"
            onSubmit={(event) => void handleRenameSubmit(event)}
          >
            <div className="flex flex-col gap-1.5">
              <Label htmlFor={`${formId}-rename-name`}>New name</Label>
              <Input
                id={`${formId}-rename-name`}
                required
                autoFocus
                value={renameValue}
                onChange={(event) => setRenameValue(event.target.value)}
                disabled={renamePending}
              />
            </div>
          </form>
          <DialogFooter>
            <Button type="submit" form={`${formId}-rename`} disabled={renamePending}>
              {renamePending ? 'Saving…' : 'Save'}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <AlertDialog open={deleteTarget !== null} onOpenChange={closeDeleteDialog}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Delete &quot;{deleteLabel}&quot;?</AlertDialogTitle>
            <AlertDialogDescription>Its messages are deleted too. This can&apos;t be undone.</AlertDialogDescription>
          </AlertDialogHeader>
          {deleteError && (
            <div role="alert" className="rounded-lg bg-destructive/10 p-3 text-sm text-destructive">
              {deleteError}
            </div>
          )}
          <AlertDialogFooter>
            <AlertDialogCancel disabled={deletePending}>Cancel</AlertDialogCancel>
            <AlertDialogAction variant="destructive" disabled={deletePending} onClick={() => void handleDeleteConfirm()}>
              {deletePending ? 'Deleting…' : 'Delete'}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  )
}
