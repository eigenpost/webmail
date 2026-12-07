/**
 * New folder, New subfolder, Rename, Move, Hide or Show, Delete all (or Empty) and Delete
 * for a folder, with their dialogs: one set for Settings → Folders and the sidebar's
 * right-click menu alike. The caller owns the `useFolderActions` instance, so a row
 * elsewhere can show the same pending state.
 */
import {
  ArrowDownIcon,
  ArrowUpIcon,
  CheckCheckIcon,
  EyeIcon,
  EyeOffIcon,
  FolderInputIcon,
  FolderPenIcon,
  FolderPlusIcon,
  FolderXIcon,
  Trash2Icon,
} from 'lucide-react'
import { useContext, useId, useState, type FormEvent, type ReactNode, type RefObject } from 'react'
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@eigenpost/ui/components/alert-dialog'
import { Button } from '@eigenpost/ui/components/button'
import { DeleteAllDialog } from '@/components/delete-all-dialog'
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@eigenpost/ui/components/dialog'
import { Input } from '@eigenpost/ui/components/input'
import { Label } from '@eigenpost/ui/components/label'
import type { MenuAction } from '@/components/action-menu'
import { NotifyContext } from '@eigenpost/ui/lib/notify'
import { ApiError } from '@/lib/api'
import type { UseFolderActionsResult } from '@/hooks/use-folder-actions'
import { folderDisplayName, folderEmpties, folderRole, ignoresReadState, isOwnFolder, type FolderRole } from '@/lib/folder-role'
import { useFolderOrder, type FolderOrder } from '@/hooks/use-folder-order'
import type { Folder, SpecialFolders } from '@eigenpost/api/types'
import { t, useT } from '@/i18n'

const SYSTEM_ROLES: ReadonlySet<FolderRole> = new Set(['inbox', 'sent', 'drafts', 'scheduled', 'trash', 'junk', 'archive'])

/** A folder the server made: it can be emptied but not renamed or deleted. */
export function isSystemFolder(folder: Folder, specialFolders: SpecialFolders | null): boolean {
  const role = folderRole(folder.name, folder.attributes)
  if (role !== null && SYSTEM_ROLES.has(role)) return true
  if (!specialFolders) return false
  return folder.name === specialFolders.trash || folder.name === specialFolders.archive || folder.name === specialFolders.rejects
}

export function folderLabel(folder: Folder): string {
  return folderDisplayName(folder.name, folderRole(folder.name, folder.attributes))
}

/** IMAP LIST-EXTENDED's subscription marker (RFC 5258): a folder without it is hidden
 * from the folder list, when the server reports it at all. */
export const SUBSCRIBED_ATTRIBUTE = '\\Subscribed'

/** Whether a new folder can go inside `folder`: the server must use a hierarchy and
 * allow children there. */
function holdsSubfolders(folder: Folder): boolean {
  return folder.delimiter !== '' && !folder.attributes.includes('\\Noinferiors') && !folder.attributes.includes('\\NonExistent')
}

/** The folder's own name, without the folders it sits in. */
function leafName(folder: Folder): string {
  if (!folder.delimiter) return folder.name
  return folder.name.slice(folder.name.lastIndexOf(folder.delimiter) + folder.delimiter.length)
}

/** The folder it sits in; '' at the top level. */
function parentName(folder: Folder): string {
  if (!folder.delimiter) return ''
  const at = folder.name.lastIndexOf(folder.delimiter)
  return at === -1 ? '' : folder.name.slice(0, at)
}

/** The whole path, so two folders with the same name in different places tell apart in
 * Move's list. */
function pathLabel(folder: Folder): string {
  if (folderRole(folder.name, folder.attributes) !== null || !folder.delimiter) return folderLabel(folder)
  return folder.name
    .split(folder.delimiter)
    .map((segment, index) => (index === 0 && segment.toLowerCase() === 'inbox' ? t('reading.folder.inbox') : segment))
    .join(' / ')
}

/** What the folder menu offers beyond the dialogs, where its caller can do it. */
export interface FolderMenuExtras {
  markAllRead?: (folder: Folder) => void
  /** The server reports subscription, so Hide and Show mean something. */
  subscriptionKnown?: boolean
}

/** A folder's right-click items: Mark all as read; New subfolder…, Rename…, Move to;
 * Move up and down; Hide or Show; Delete all… or Empty Trash…, Delete folder…. The ones
 * that remove mail or the folder come last, in their own group, so they never sit next to
 * an everyday action. A folder the server made can't be renamed, moved, hidden or deleted. */
export function folderMenuGroups(
  folder: Folder,
  specialFolders: SpecialFolders | null,
  dialogs: FolderDialogs,
  pending: boolean,
  extras: FolderMenuExtras = {},
): MenuAction[][] {
  const own = !isSystemFolder(folder, specialFolders)
  const empties = folderEmpties(folder, specialFolders)
  const { markAllRead, subscriptionKnown = false } = extras
  const { order } = dialogs
  const moveTargets = own ? dialogs.moveTargets(folder) : []
  const subscribed = folder.attributes.includes(SUBSCRIBED_ATTRIBUTE)
  const place = isOwnFolder(folder, specialFolders?.rejects ?? null) ? order.own.indexOf(folder.name) : -1
  // Sent and Drafts hold the person's own mail: read or unread means nothing there.
  const readable = markAllRead !== undefined && !ignoresReadState(folderRole(folder.name, folder.attributes))
  return [
    readable
      ? [
          {
            id: 'markAllRead',
            label: t('shell.folderDialogs.markAllRead'),
            icon: <CheckCheckIcon />,
            run: () => markAllRead(folder),
            disabled: folder.unseen === 0,
          },
        ]
      : [],
    [
      ...(holdsSubfolders(folder)
        ? [{ id: 'createIn', label: t('shell.folderDialogs.newSubfolderMenu'), icon: <FolderPlusIcon />, run: () => dialogs.createIn(folder), disabled: pending }]
        : []),
      ...(own ? [{ id: 'rename', label: t('shell.folderDialogs.renameMenu'), icon: <FolderPenIcon />, run: () => dialogs.rename(folder), disabled: pending }] : []),
      ...(moveTargets.length > 0
        ? [
            {
              id: 'move',
              label: t('list.actions.moveTo'),
              icon: <FolderInputIcon />,
              run: () => {},
              disabled: pending,
              submenu: moveTargets.map((target) => ({
                id: `move:${target.name}`,
                label: target.label,
                run: () => dialogs.move(folder, target.name),
              })),
            },
          ]
        : []),
    ],
    own && place !== -1
      ? [
          { id: 'moveUp', label: t('shell.folderDialogs.moveUp'), icon: <ArrowUpIcon />, run: () => order.moveUp(folder.name), disabled: place === 0 },
          {
            id: 'moveDown',
            label: t('shell.folderDialogs.moveDown'),
            icon: <ArrowDownIcon />,
            run: () => order.moveDown(folder.name),
            disabled: place === order.own.length - 1,
          },
        ]
      : [],
    own && subscriptionKnown
      ? [
          subscribed
            ? { id: 'hide', label: t('shell.folderDialogs.hide'), icon: <EyeOffIcon />, run: () => dialogs.setSubscribed(folder, false), disabled: pending }
            : { id: 'show', label: t('shell.folderDialogs.show'), icon: <EyeIcon />, run: () => dialogs.setSubscribed(folder, true), disabled: pending },
        ]
      : [],
    [
      {
        id: 'deleteAll',
        label: empties ? t('shell.folderDialogs.emptyMenu', { folder: folderLabel(folder) }) : t('shell.folderDialogs.deleteAllMenu'),
        icon: <Trash2Icon />,
        run: () => dialogs.deleteAll(folder.name),
        disabled: pending || folder.exists === 0,
        // Red like Delete folder even where Undo can bring the mail back: it clears a whole folder.
        destructive: true,
      },
      ...(own
        ? [
            {
              id: 'delete',
              label: t('shell.folderDialogs.deleteMenu'),
              icon: <FolderXIcon />,
              run: () => dialogs.remove(folder.name),
              disabled: pending,
              destructive: true,
            },
          ]
        : []),
    ],
  ]
}

export interface FolderDialogs {
  /** New folder…: a top-level folder. */
  create: () => void
  /** New subfolder…: a folder inside `parent`. */
  createIn: (parent: Folder) => void
  rename: (folder: Folder) => void
  /** Where `folder` can move to; `name: ''` is the top level. */
  moveTargets: (folder: Folder) => { name: string; label: string }[]
  /** Moves `folder` inside the folder named `parent`, or to the top level with ''. */
  move: (folder: Folder, parent: string) => void
  /** Shows the folder in the folder list or hides it (IMAP subscription). */
  setSubscribed: (folder: Folder, subscribed: boolean) => void
  remove: (name: string) => void
  deleteAll: (name: string) => void
  /** Render once, anywhere: the dialogs portal out. */
  dialogs: ReactNode
  /** The person's own folders' order: Move up and Move down, and a rename keeps its place. */
  order: FolderOrder
}

export function useFolderDialogs({
  accountId,
  folders,
  specialFolders,
  actions,
  refetch,
  focusAfterDeleted,
  onRenamed,
  onRemoved,
}: {
  accountId: string
  folders: Folder[] | null
  specialFolders: SpecialFolders | null
  actions: UseFolderActionsResult
  refetch: () => void
  focusAfterDeleted?: RefObject<HTMLElement | null>
  onRenamed?: (from: string, to: string) => void
  onRemoved?: (name: string) => void
}): FolderDialogs {
  const t = useT()
  const formId = useId()
  const order = useFolderOrder(accountId, folders, specialFolders?.rejects ?? null)
  const notify = useContext(NotifyContext)
  const [createOpen, setCreateOpen] = useState(false)
  // Where New folder puts it: null is the top level.
  const [createParent, setCreateParent] = useState<Folder | null>(null)
  const [newName, setNewName] = useState('')
  const [renameTarget, setRenameTarget] = useState<string | null>(null)
  const [renameValue, setRenameValue] = useState('')
  const [deleteTarget, setDeleteTarget] = useState<string | null>(null)
  const [deleteAllTarget, setDeleteAllTarget] = useState<string | null>(null)
  const deleteAllFolder = folders?.find((folder) => folder.name === deleteAllTarget) ?? null
  const deleteFolderEntry = folders?.find((folder) => folder.name === deleteTarget)
  const deleteLabel = deleteFolderEntry ? folderLabel(deleteFolderEntry) : deleteTarget

  function closeCreate(open: boolean) {
    setCreateOpen(open)
    if (!open) {
      setNewName('')
      actions.reset()
    }
  }

  async function handleCreateSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const outcome = await actions.createFolder(createParent?.name ?? '', newName.trim(), createParent?.delimiter)
    if (outcome.ok) closeCreate(false)
  }

  // Move and Hide or Show have no dialog to show a failure in: it goes to the bottom message.
  function report(error: unknown) {
    actions.reset()
    const text = error instanceof ApiError && error.message ? error.message : t('shell.folderActions.genericError')
    if (notify) notify({ tone: 'danger', text })
    else console.error(text, error)
  }

  function moveTargets(folder: Folder): { name: string; label: string }[] {
    if (!folder.delimiter || !folders) return []
    const inside = folder.name + folder.delimiter
    const current = parentName(folder)
    const targets = folders
      .filter(
        (candidate) =>
          candidate.name !== folder.name &&
          candidate.name !== current &&
          !candidate.name.startsWith(inside) &&
          candidate.delimiter === folder.delimiter &&
          holdsSubfolders(candidate) &&
          // Rejects shows only as Refused inside Spam, never as a place to file.
          folderRole(candidate.name, candidate.attributes) !== 'rejects',
      )
      .map((candidate) => ({ name: candidate.name, label: pathLabel(candidate) }))
    return current === '' ? targets : [{ name: '', label: t('shell.folderDialogs.topLevel') }, ...targets]
  }

  async function move(folder: Folder, parent: string) {
    const to = parent === '' ? leafName(folder) : parent + folder.delimiter + leafName(folder)
    const outcome = await actions.renameFolder(folder.name, to)
    if (!outcome.ok) {
      report(outcome.error)
      return
    }
    order.rename(folder.name, to)
    onRenamed?.(folder.name, to)
  }

  async function setSubscribed(folder: Folder, subscribed: boolean) {
    const outcome = await (subscribed ? actions.subscribeFolder(folder.name) : actions.unsubscribeFolder(folder.name))
    if (!outcome.ok) report(outcome.error)
  }

  function closeRename(open: boolean) {
    if (!open) {
      setRenameTarget(null)
      setRenameValue('')
      actions.reset()
    }
  }

  async function handleRenameSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (renameTarget === null) return
    const to = renameValue.trim()
    const outcome = await actions.renameFolder(renameTarget, to)
    if (!outcome.ok) return
    order.rename(renameTarget, to)
    onRenamed?.(renameTarget, to)
    closeRename(false)
  }

  function closeDelete(open: boolean) {
    if (!open) {
      setDeleteTarget(null)
      actions.reset()
    }
  }

  async function handleDeleteConfirm() {
    if (deleteTarget === null) return
    const outcome = await actions.deleteFolder(deleteTarget)
    if (!outcome.ok) return
    onRemoved?.(deleteTarget)
    closeDelete(false)
  }

  const { state } = actions
  const createPending = state.status === 'pending' && state.kind === 'create'
  const createError = state.status === 'error' && state.kind === 'create' ? state.message : null
  const renamePending = state.status === 'pending' && state.kind === 'rename' && state.folder === renameTarget
  const renameError =
    state.status === 'error' && state.kind === 'rename' && state.folder === renameTarget ? state.message : null
  const deletePending = state.status === 'pending' && state.kind === 'delete' && state.folder === deleteTarget
  const deleteError =
    state.status === 'error' && state.kind === 'delete' && state.folder === deleteTarget ? state.message : null

  const dialogs = (
    <>
      <Dialog open={createOpen} onOpenChange={closeCreate}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>
              {createParent
                ? t('shell.folderDialogs.newSubfolder', { folder: pathLabel(createParent) })
                : t('shell.folderDialogs.newFolder')}
            </DialogTitle>
          </DialogHeader>
          {createError && (
            <div role="alert" className="rounded-lg bg-destructive/10 p-3 text-sm text-destructive">
              {createError}
            </div>
          )}
          <form id={`${formId}-create`} className="flex flex-col gap-4" onSubmit={(event) => void handleCreateSubmit(event)}>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor={`${formId}-create-name`}>{t('shell.folderDialogs.name')}</Label>
              <Input
                id={`${formId}-create-name`}
                required
                autoFocus
                value={newName}
                onChange={(event) => setNewName(event.target.value)}
                disabled={createPending}
              />
            </div>
          </form>
          <DialogFooter>
            <Button type="submit" form={`${formId}-create`} disabled={createPending}>
              {createPending ? t('shell.folderDialogs.creating') : t('shell.folderDialogs.create')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog open={renameTarget !== null} onOpenChange={closeRename}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t('shell.folderDialogs.renameFolder')}</DialogTitle>
          </DialogHeader>
          {renameError && (
            <div role="alert" className="rounded-lg bg-destructive/10 p-3 text-sm text-destructive">
              {renameError}
            </div>
          )}
          <form id={`${formId}-rename`} className="flex flex-col gap-4" onSubmit={(event) => void handleRenameSubmit(event)}>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor={`${formId}-rename-name`}>{t('shell.folderDialogs.newName')}</Label>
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
              {renamePending ? t('shell.folderDialogs.renaming') : t('shell.folderDialogs.rename')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <DeleteAllDialog
        open={deleteAllFolder !== null}
        onOpenChange={(open) => {
          if (!open) setDeleteAllTarget(null)
        }}
        accountId={accountId}
        folder={deleteAllFolder}
        specialFolders={specialFolders}
        onDeleted={refetch}
        onFoldersChanged={refetch}
        focusAfterDeleted={focusAfterDeleted}
      />

      <AlertDialog open={deleteTarget !== null} onOpenChange={closeDelete}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t('shell.folderDialogs.deleteTitle', { folder: deleteLabel ?? '' })}</AlertDialogTitle>
            <AlertDialogDescription>{t('shell.folderDialogs.deleteDescription')}</AlertDialogDescription>
          </AlertDialogHeader>
          {deleteError && (
            <div role="alert" className="rounded-lg bg-destructive/10 p-3 text-sm text-destructive">
              {deleteError}
            </div>
          )}
          <AlertDialogFooter>
            <AlertDialogCancel disabled={deletePending}>{t('common.cancel')}</AlertDialogCancel>
            <AlertDialogAction variant="destructive" disabled={deletePending} onClick={() => void handleDeleteConfirm()}>
              {deletePending ? t('shell.folderDialogs.deleting') : t('common.delete')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  )

  return {
    create: () => {
      actions.reset()
      setCreateParent(null)
      setCreateOpen(true)
    },
    createIn: (parent) => {
      actions.reset()
      setCreateParent(parent)
      setCreateOpen(true)
    },
    moveTargets,
    move: (folder, parent) => void move(folder, parent),
    setSubscribed: (folder, subscribed) => void setSubscribed(folder, subscribed),
    rename: (folder) => {
      actions.reset()
      setRenameTarget(folder.name)
      setRenameValue(folder.name)
    },
    remove: setDeleteTarget,
    deleteAll: setDeleteAllTarget,
    dialogs,
    order,
  }
}
