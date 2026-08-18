/**
 * `FolderList` renders a column of icon-only `SidebarMenu` buttons on the icon rail
 * (`app-sidebar.tsx`) from the live folder list its parent (`App.tsx`) fetches via
 * `useFolders` — an icon per folder (guessed from its name; IMAP servers don't
 * reliably expose SPECIAL-USE attributes this app can depend on), an unseen-count
 * badge, and a hover tooltip carrying the actual name, since the rail never shows
 * text. Error states are distinguished per `ApiErrorCode` (contracts/rest-api.md)
 * rather than shown as one generic message, since "server unreachable" and "please
 * sign in again" call for different user reactions.
 *
 * Deliberately does *not* call `useFolders` itself: it used to, independently of
 * `App.tsx`'s own call for `specialFolders`, which meant the two could never observe
 * each other's `refetch()` — e.g. marking a message read in `message-list.tsx` had no
 * way to make *this* component's unseen-count badge update, since it was reading from
 * a completely separate fetch. `App.tsx` is now the one live `useFolders` call this
 * account's whole mailbox shell shares.
 *
 * User Story 3 (specs/006-search-and-folder-management-frontend) adds create/rename/
 * delete/subscribe/unsubscribe on top of that same rail via `useFolderActions`
 * (`FolderMutationState`, data-model.md), rather than reskinning it into the app's
 * "Buzzer Panel" visual world — DESIGN.md is explicit that the mailbox shell/sidebar
 * stays on default shadcn tokens until a deliberate later pass brings it into that
 * world, so every control below is a plain, familiar shadcn primitive composition
 * (Operate-mode guidance: earned familiarity over expression).
 *
 * Protected-folder derivation (research.md §3): a folder's rename/delete affordances
 * are proactively disabled here only for INBOX (by name) and `specialFolders.trash`/
 * `.archive` — not a full reimplementation of the backend's name-fallback list. Any
 * other folder the backend still protects (e.g. a plain "Sent"/"Drafts" on a server
 * with no SPECIAL-USE attributes) surfaces its `409 protected_folder` rejection
 * verbatim instead (FR-009), rather than the frontend guessing wrong and hiding a
 * legitimate action.
 *
 * Subscription-based visibility has a real environment gap worth documenting: this
 * project's own dev/test Greenmail server has no LIST-EXTENDED support, so
 * `Folder.attributes` never carries `"\Subscribed"` there at all (backend
 * `folders.go`) — filtering the rail to "only `\Subscribed` folders" unconditionally
 * would make every folder vanish in that environment. Instead, subscription-based
 * filtering only activates when at least one folder in the current list actually
 * carries `"\Subscribed"` (a positive signal the server/account combination tracks
 * it); otherwise every folder stays visible, exactly as before this feature. A "Show
 * hidden folders" toggle still surfaces anything filtered out, so an accidental
 * unsubscribe is always recoverable from this same view.
 */
import { type FormEvent, useId, useState } from 'react'
import {
  ArchiveIcon,
  BellIcon,
  BellOffIcon,
  EyeIcon,
  EyeOffIcon,
  FileTextIcon,
  FolderIcon,
  InboxIcon,
  MoreVerticalIcon,
  PencilIcon,
  PlusIcon,
  SendIcon,
  ShieldAlertIcon,
  Trash2Icon,
} from 'lucide-react'
import { ApiError } from '@/lib/api'
import type { Folder, SpecialFolders } from '@/lib/api-types'
import { useFolderActions } from '@/hooks/use-folder-actions'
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
  DialogTrigger,
} from '@/components/ui/dialog'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Skeleton } from '@/components/ui/skeleton'
import { SidebarMenu, SidebarMenuAction, SidebarMenuButton, SidebarMenuItem } from '@/components/ui/sidebar'

export interface FolderListProps {
  /** Needed for every create/rename/delete/subscribe/unsubscribe request
   * (`useFolderActions`) — the same id `App.tsx` already threads to every other
   * account-scoped child (`MessageList`, `MessageView`, `FiltersButton`).
   *
   * Optional (defaults to `''`, under which every mutation harmlessly no-ops via a
   * `404`/`not_found`-shaped failure surfaced through the normal error paths below)
   * purely so this component keeps type-checking against `app-sidebar.tsx`'s current
   * call site without editing that file — see this file's top comment. Once
   * `app-sidebar.tsx` is updated to pass its own already-available `accountId` prop
   * through (a one-line change), folder management becomes fully live. */
  accountId?: string
  folders: Folder[] | null
  loading: boolean
  error: ApiError | Error | null
  selectedFolder: string | null
  onSelectFolder: (folderName: string) => void
  /** From the same live `useFolders` call `App.tsx` already shares — used to derive
   * protected-folder status (research.md §3), same source `message-list.tsx`/
   * `message-view.tsx` already read it from for Archive/Delete availability.
   *
   * Optional (defaults to `null`, under which only INBOX is proactively protected) —
   * see `accountId`'s doc comment above; this needs the same one-line `App.tsx` ->
   * `app-sidebar.tsx` -> here wiring to reach its full research.md §3 behavior. */
  specialFolders?: SpecialFolders | null
  /** `useFolders`' `refetch` — called by `useFolderActions` after every successful
   * mutation so this rail (and every other consumer of the shared folder list) picks
   * up the change.
   *
   * Optional (defaults to a no-op, under which a successful mutation still succeeds
   * but the rail only picks up the change on the next unrelated refetch elsewhere in
   * the app) — see `accountId`'s doc comment above for the same wiring gap. */
  refetch?: () => void
}

const noop = () => {}

/** IMAP LIST-EXTENDED's subscription marker (RFC 5258) — see this file's top comment
 * for why its *presence anywhere in the list* gates subscription-based filtering
 * rather than its absence on any one folder meaning "unsubscribed." */
const SUBSCRIBED_ATTRIBUTE = '\\Subscribed'

/** Sentinel `Select` value for "no parent" (top-level) — `Select` primitives in this
 * codebase reserve `''` for their own internal placeholder state (see
 * `add-account-dialog.tsx`'s TLS-mode select for the same non-empty-sentinel
 * convention), so a real empty string can't be used as an item value here even though
 * `createFolder`'s own `parent: ''` wire value means exactly this. */
const TOP_LEVEL_VALUE = '__top_level__'

/** Best-effort icon guess from a folder's name — real servers vary wildly in naming
 * ("Trash" vs "Deleted Items" vs "Deleted Messages"), so this matches loosely rather
 * than relying on any single canonical name. */
function iconForFolder(name: string) {
  const lower = name.toLowerCase()
  if (lower === 'inbox') return InboxIcon
  if (lower.includes('sent')) return SendIcon
  if (lower.includes('draft')) return FileTextIcon
  if (lower.includes('trash') || lower.includes('deleted')) return Trash2Icon
  if (lower.includes('junk') || lower.includes('spam')) return ShieldAlertIcon
  if (lower.includes('archive')) return ArchiveIcon
  return FolderIcon
}

/** research.md §3: INBOX by name, plus `specialFolders.trash`/`.archive` — see this
 * file's top comment for why this is deliberately not a full reimplementation of the
 * backend's name-fallback list. */
function isProtectedFolder(name: string, specialFolders: SpecialFolders | null): boolean {
  if (name.toLowerCase() === 'inbox') return true
  if (!specialFolders) return false
  return name === specialFolders.trash || name === specialFolders.archive
}

export function FolderList({
  accountId = '',
  folders: data,
  loading,
  error,
  selectedFolder,
  onSelectFolder,
  specialFolders = null,
  refetch = noop,
}: FolderListProps) {
  const actions = useFolderActions(accountId, refetch)
  const formId = useId()

  const [createOpen, setCreateOpen] = useState(false)
  const [newName, setNewName] = useState('')
  const [newParent, setNewParent] = useState(TOP_LEVEL_VALUE)
  const [renameTarget, setRenameTarget] = useState<string | null>(null)
  const [renameValue, setRenameValue] = useState('')
  const [deleteTarget, setDeleteTarget] = useState<string | null>(null)
  const [showHidden, setShowHidden] = useState(false)

  function closeCreateDialog(open: boolean) {
    setCreateOpen(open)
    if (!open) {
      setNewName('')
      setNewParent(TOP_LEVEL_VALUE)
      actions.reset()
    }
  }

  async function handleCreateSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const parent = newParent === TOP_LEVEL_VALUE ? '' : newParent
    const ok = await actions.createFolder(parent, newName.trim())
    if (ok) {
      closeCreateDialog(false)
    }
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
    if (ok) {
      closeRenameDialog(false)
    }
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
    if (ok) {
      closeDeleteDialog(false)
    }
  }

  function handleToggleSubscribed(folder: Folder, isSubscribed: boolean) {
    if (isSubscribed) {
      void actions.unsubscribeFolder(folder.name)
    } else {
      void actions.subscribeFolder(folder.name)
    }
  }

  const createTrigger = (
    <SidebarMenuItem>
      <DialogTrigger
        render={
          <SidebarMenuButton
            aria-label="New folder"
            tooltip={{ children: 'New folder', hidden: false }}
            className="size-9 justify-center p-0"
          />
        }
      >
        <PlusIcon />
      </DialogTrigger>
    </SidebarMenuItem>
  )

  const createPending = actions.state.status === 'pending' && actions.state.kind === 'create'
  const createError =
    actions.state.status === 'error' && actions.state.kind === 'create' ? actions.state.message : null

  const createDialog = (
    <Dialog open={createOpen} onOpenChange={closeCreateDialog}>
      {createTrigger}
      <DialogContent>
        <DialogHeader>
          <DialogTitle>New folder</DialogTitle>
          <DialogDescription>Choose a name and, optionally, an existing folder to nest it under.</DialogDescription>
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
              value={newName}
              onChange={(event) => setNewName(event.target.value)}
              disabled={createPending}
            />
          </div>
          <div className="flex flex-col gap-1.5">
            <Label htmlFor={`${formId}-create-parent`}>Parent folder</Label>
            <Select
              value={newParent}
              onValueChange={(value) => setNewParent(value ?? TOP_LEVEL_VALUE)}
              disabled={createPending}
            >
              <SelectTrigger id={`${formId}-create-parent`} className="w-full">
                <SelectValue>{(value: string) => (value === TOP_LEVEL_VALUE ? 'Top level' : value)}</SelectValue>
              </SelectTrigger>
              <SelectContent>
                <SelectItem value={TOP_LEVEL_VALUE}>Top level</SelectItem>
                {(data ?? []).map((folder) => (
                  <SelectItem key={folder.name} value={folder.name}>
                    {folder.name}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
        </form>
        <DialogFooter>
          <Button type="submit" form={`${formId}-create`} disabled={createPending}>
            {createPending ? 'Creating…' : 'Create folder'}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )

  const renamePending =
    actions.state.status === 'pending' && actions.state.kind === 'rename' && actions.state.folder === renameTarget
  const renameError =
    actions.state.status === 'error' && actions.state.kind === 'rename' && actions.state.folder === renameTarget
      ? actions.state.message
      : null

  const renameDialog = (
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
  )

  const deletePending =
    actions.state.status === 'pending' && actions.state.kind === 'delete' && actions.state.folder === deleteTarget
  const deleteError =
    actions.state.status === 'error' && actions.state.kind === 'delete' && actions.state.folder === deleteTarget
      ? actions.state.message
      : null

  const deleteDialog = (
    <AlertDialog open={deleteTarget !== null} onOpenChange={closeDeleteDialog}>
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>Delete &quot;{deleteTarget}&quot;?</AlertDialogTitle>
          <AlertDialogDescription>
            This permanently deletes the folder and cannot be undone.
          </AlertDialogDescription>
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
  )

  const bannerError =
    actions.state.status === 'error' && (actions.state.kind === 'subscribe' || actions.state.kind === 'unsubscribe')
      ? actions.state
      : null

  const errorBanner = bannerError && (
    <div role="alert" className="flex items-start justify-between gap-2 p-3 text-xs text-destructive">
      <span>{bannerError.message}</span>
      <button
        type="button"
        onClick={() => actions.reset()}
        className="shrink-0 font-medium underline underline-offset-2"
      >
        Dismiss
      </button>
    </div>
  )

  // `loading`/`error` are only checked when there's no `data` yet: once a folder list
  // has loaded once, a `refetch()` (fired after every mark-read/unread, archive, or
  // delete, so the unseen badges below stay current) revalidates silently — it must
  // never flash the whole rail back to a loading skeleton, and a transient refetch
  // failure must not blank out an otherwise-good, already-visible rail either.
  if (!data) {
    if (loading) {
      return (
        <div className="flex flex-col items-center gap-2" role="status">
          <span className="sr-only">Loading folders…</span>
          {Array.from({ length: 5 }).map((_, i) => (
            <Skeleton key={i} className="size-9 shrink-0 rounded-md" />
          ))}
        </div>
      )
    }

    if (error) {
      const code = error instanceof ApiError ? error.code : undefined
      let message = 'Something went wrong loading folders.'
      if (code === 'imap_unavailable') {
        message = 'Mail server unreachable. There is a problem connecting to IMAP right now.'
      } else if (code === 'reauth_required') {
        message = 'Please sign in again to view your folders.'
      }
      return (
        <div className="p-3 text-sm text-destructive" role="alert">
          {message}
        </div>
      )
    }
  }

  const folders = data ?? []
  // See this file's top comment: subscription-based filtering only activates when at
  // least one folder demonstrably carries "\Subscribed" (a positive signal the
  // server/account combination tracks it) — never from its absence alone, since an
  // account on a server with no LIST-EXTENDED support would otherwise lose every
  // folder from the rail.
  const subscriptionFilteringActive = folders.some((folder) => folder.attributes.includes(SUBSCRIBED_ATTRIBUTE))
  const hiddenFolders = subscriptionFilteringActive
    ? folders.filter((folder) => !folder.attributes.includes(SUBSCRIBED_ATTRIBUTE))
    : []
  const visibleFolders =
    subscriptionFilteringActive && !showHidden
      ? folders.filter((folder) => folder.attributes.includes(SUBSCRIBED_ATTRIBUTE))
      : folders

  if (folders.length === 0) {
    return (
      <div className="flex flex-col items-center gap-2">
        {createDialog}
        <div className="p-3 text-sm text-muted-foreground">No folders</div>
      </div>
    )
  }

  return (
    <>
      <SidebarMenu aria-label="Folders">
        {createDialog}
        {visibleFolders.map((folder) => {
          const isSelected = folder.name === selectedFolder
          const Icon = iconForFolder(folder.name)
          const protectedFolder = isProtectedFolder(folder.name, specialFolders)
          const isSubscribed = !subscriptionFilteringActive || folder.attributes.includes(SUBSCRIBED_ATTRIBUTE)
          const hidden = subscriptionFilteringActive && !isSubscribed
          const menuPending = actions.state.status === 'pending' && actions.state.folder === folder.name
          return (
            <SidebarMenuItem key={folder.name} className={hidden ? 'opacity-50' : undefined}>
              <SidebarMenuButton
                isActive={isSelected}
                aria-current={isSelected ? 'true' : undefined}
                aria-label={folder.name}
                onClick={() => onSelectFolder(folder.name)}
                tooltip={{ children: hidden ? `${folder.name} (hidden)` : folder.name, hidden: false }}
                className="size-9 justify-center p-0"
              >
                <Icon />
              </SidebarMenuButton>
              {folder.unseen > 0 && (
                <span className="pointer-events-none absolute -top-1 -right-1 flex h-4 min-w-4 items-center justify-center rounded-full bg-primary px-1 text-[10px] font-semibold text-primary-foreground tabular-nums transition-opacity group-focus-within/menu-item:opacity-0 group-hover/menu-item:opacity-0">
                  {folder.unseen > 99 ? '99+' : folder.unseen}
                </span>
              )}
              <DropdownMenu>
                <DropdownMenuTrigger
                  render={
                    <SidebarMenuAction
                      showOnHover
                      disabled={menuPending}
                      aria-label={`${folder.name} folder actions`}
                    />
                  }
                >
                  <MoreVerticalIcon />
                </DropdownMenuTrigger>
                <DropdownMenuContent align="start" side="right">
                  {protectedFolder ? (
                    <>
                      <DropdownMenuItem disabled className="flex-col items-start gap-0">
                        <span>Rename</span>
                        <span className="text-[10px] text-muted-foreground">
                          This is a protected folder and can&apos;t be renamed.
                        </span>
                      </DropdownMenuItem>
                      <DropdownMenuItem disabled className="flex-col items-start gap-0" variant="destructive">
                        <span>Delete</span>
                        <span className="text-[10px] text-muted-foreground">
                          This is a protected folder and can&apos;t be deleted.
                        </span>
                      </DropdownMenuItem>
                    </>
                  ) : (
                    <>
                      <DropdownMenuItem onClick={() => openRenameDialog(folder)}>
                        <PencilIcon />
                        Rename
                      </DropdownMenuItem>
                      <DropdownMenuItem variant="destructive" onClick={() => setDeleteTarget(folder.name)}>
                        <Trash2Icon />
                        Delete
                      </DropdownMenuItem>
                    </>
                  )}
                  <DropdownMenuSeparator />
                  <DropdownMenuItem onClick={() => handleToggleSubscribed(folder, isSubscribed)}>
                    {isSubscribed ? <BellOffIcon /> : <BellIcon />}
                    {isSubscribed ? 'Unsubscribe' : 'Subscribe'}
                  </DropdownMenuItem>
                </DropdownMenuContent>
              </DropdownMenu>
            </SidebarMenuItem>
          )
        })}
        {subscriptionFilteringActive && hiddenFolders.length > 0 && (
          <SidebarMenuItem>
            <SidebarMenuButton
              aria-label={showHidden ? 'Hide unsubscribed folders' : 'Show hidden folders'}
              aria-pressed={showHidden}
              tooltip={{
                children: showHidden ? 'Hide unsubscribed folders' : 'Show hidden folders',
                hidden: false,
              }}
              onClick={() => setShowHidden((prev) => !prev)}
              className="size-9 justify-center p-0 text-muted-foreground"
            >
              {showHidden ? <EyeOffIcon /> : <EyeIcon />}
            </SidebarMenuButton>
          </SidebarMenuItem>
        )}
      </SidebarMenu>
      {renameDialog}
      {deleteDialog}
      {errorBanner}
    </>
  )
}
