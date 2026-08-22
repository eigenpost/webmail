/**
 * `FolderSettingsSection` is the Folders section of `/settings` (`settings-view.tsx`)
 * — full folder management (create/rename/delete/subscribe/unsubscribe), following the
 * exact list-with-actions-and-dialogs pattern `account-settings-section.tsx` already
 * established for this page: a header, loading skeletons, an error banner, a `<ul>` of
 * rows, an "Add X" button, and dialogs for the create/rename flows.
 *
 * User Story 3 (specs/006-search-and-folder-management-frontend) originally put these
 * controls into the icon-only sidebar rail (`folder-list.tsx`) via a hover-revealed
 * per-folder context menu — that placement was rejected as too confusing for a rail
 * meant only for folder *selection*, and `folder-list.tsx` has been reverted back to
 * read-only. Management lives here instead: folder names as readable text, actions as
 * always-visible buttons, not hidden behind hover. This also matches DESIGN.md's note
 * that the mailbox shell/settings/security surfaces stay on default shadcn tokens
 * (Operate mode: earned familiarity over expression, same visual density as the
 * Accounts section beside it) — the "Buzzer Panel" world governs the auth surfaces
 * only and is deliberately not extended here.
 *
 * Fetches its own live `useFolders(activeAccountId)` rather than reaching into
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
 * The subscribed toggle reflects `folder.attributes` for `\Subscribed` (RFC 5258)
 * as reported by *this* account's server — some servers (including this project's own
 * dev Greenmail, which has no LIST-EXTENDED support) never report it on any folder,
 * in which case every toggle simply starts unchecked; the toggle itself still issues a
 * real subscribe/unsubscribe request regardless; this is a known environment gap
 * documented at the same source (`folder-list.tsx`'s prior history), not something
 * this component can detect or work around.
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
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Skeleton } from '@/components/ui/skeleton'
import { Switch } from '@/components/ui/switch'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'
import { useFolderActions } from '@/hooks/use-folder-actions'
import { useFolders } from '@/hooks/use-folders'
import { useSession } from '@/hooks/use-session'
import type { Folder, SpecialFolders } from '@/lib/api-types'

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

export function FolderSettingsSection() {
  const { activeAccountId } = useSession()
  const accountId = activeAccountId ?? ''
  const { data: folders, specialFolders, error, loading, refetch } = useFolders(accountId)
  const actions = useFolderActions(accountId, refetch)
  const formId = useId()

  const [addOpen, setAddOpen] = useState(false)
  const [newFolderName, setNewFolderName] = useState('')
  const [renameTarget, setRenameTarget] = useState<string | null>(null)
  const [renameValue, setRenameValue] = useState('')
  const [deleteTarget, setDeleteTarget] = useState<string | null>(null)

  function closeAddDialog(open: boolean) {
    setAddOpen(open)
    if (!open) {
      setNewFolderName('')
      actions.reset()
    }
  }

  async function handleCreateSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const ok = await actions.createFolder('', newFolderName.trim())
    if (ok) closeAddDialog(false)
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
    const ok = await actions.renameFolder(renameTarget, renameValue.trim())
    if (ok) closeRenameDialog(false)
  }

  function closeDeleteDialog(open: boolean) {
    if (!open) {
      setDeleteTarget(null)
      actions.reset()
    }
  }

  async function handleDeleteConfirm() {
    if (deleteTarget === null) return
    const ok = await actions.deleteFolder(deleteTarget)
    if (ok) closeDeleteDialog(false)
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

  // Subscribe/unsubscribe have no dialog of their own (a toggle is the whole
  // interaction) — their rejection surfaces as a dismissible banner instead (FR-012).
  const toggleError =
    actions.state.status === 'error' && (actions.state.kind === 'subscribe' || actions.state.kind === 'unsubscribe')
      ? actions.state
      : null

  return (
    <div className="flex flex-col gap-4">
      <header>
        <h2 className="text-base font-semibold">Folders</h2>
        <p className="text-sm text-muted-foreground">
          Create, rename, delete, and choose which folders are subscribed.
        </p>
      </header>

      {!activeAccountId && (
        <p className="text-sm text-muted-foreground">Select an account to manage its folders.</p>
      )}

      {activeAccountId && (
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

          {toggleError && (
            <div
              role="alert"
              className="flex items-start justify-between gap-2 rounded-lg bg-destructive/10 p-3 text-sm text-destructive"
            >
              <span>{toggleError.message}</span>
              <button
                type="button"
                onClick={() => actions.reset()}
                className="shrink-0 font-medium underline underline-offset-2"
              >
                Dismiss
              </button>
            </div>
          )}

          {folders && (
            <ul className="flex max-w-lg flex-col gap-1">
              {folders.map((folder) => {
                const protectedFolder = isProtectedFolder(folder.name, specialFolders)
                const isSubscribed = folder.attributes.includes(SUBSCRIBED_ATTRIBUTE)
                const rowPending = actions.state.status === 'pending' && actions.state.folder === folder.name
                const switchId = `${formId}-subscribed-${folder.name}`

                return (
                  <li key={folder.name} className="flex items-center gap-3 rounded-lg border p-3 text-sm">
                    <span className="flex-1 truncate">{folder.name}</span>

                    <div className="flex shrink-0 items-center gap-1.5">
                      <Switch
                        id={switchId}
                        size="sm"
                        checked={isSubscribed}
                        disabled={rowPending}
                        // Every row's switch would otherwise share the same accessible
                        // name ("Subscribed") — a screen-reader user tabbing through
                        // the list couldn't tell which folder a given switch is for.
                        // The visible "Subscribed" text stays (sighted users already
                        // have the folder name in the same row) but this aria-label
                        // takes over as the announced name.
                        aria-label={`${folder.name} subscribed`}
                        onCheckedChange={(checked) =>
                          void (checked ? actions.subscribeFolder(folder.name) : actions.unsubscribeFolder(folder.name))
                        }
                      />
                      <Label htmlFor={switchId} className="text-xs font-normal text-muted-foreground">
                        Subscribed
                      </Label>
                    </div>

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
                              aria-label={`Rename ${folder.name}`}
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
                        aria-label={`Rename ${folder.name}`}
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
                              aria-label={`Delete ${folder.name}`}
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
                        aria-label={`Delete ${folder.name}`}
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
            <DialogDescription>Creates a new top-level folder.</DialogDescription>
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
            <DialogDescription>{renameTarget}&apos;s contents are unaffected by renaming it.</DialogDescription>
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
            <AlertDialogTitle>Delete &quot;{deleteTarget}&quot;?</AlertDialogTitle>
            <AlertDialogDescription>This permanently deletes the folder and cannot be undone.</AlertDialogDescription>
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
