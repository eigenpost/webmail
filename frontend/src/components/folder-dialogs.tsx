/**
 * Rename, Delete all (or Empty) and Delete for a folder, with their dialogs: one set for
 * Settings → Folders and the sidebar's right-click menu alike. The caller owns the
 * `useFolderActions` instance, so a row elsewhere can show the same pending state.
 */
import { ArrowDownIcon, ArrowUpIcon, CheckCheckIcon, FolderPenIcon, FolderPlusIcon, FolderXIcon, Trash2Icon } from 'lucide-react'
import { useId, useState, type FormEvent, type ReactNode, type RefObject } from 'react'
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
import { DeleteAllDialog } from '@/components/delete-all-dialog'
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import type { MenuAction } from '@/components/action-menu'
import type { UseFolderActionsResult } from '@/hooks/use-folder-actions'
import { folderDisplayName, folderEmpties, folderRole, ignoresReadState, isOwnFolder, type FolderRole } from '@/lib/folder-role'
import { useFolderOrder, type FolderOrder } from '@/hooks/use-folder-order'
import type { Folder, SpecialFolders } from '@/lib/api-types'
import { t, useT } from '@/i18n'

const SYSTEM_ROLES: ReadonlySet<FolderRole> = new Set(['inbox', 'sent', 'drafts', 'trash', 'junk', 'archive'])

/** A folder the server made: it can be emptied but not renamed or deleted. */
export function isSystemFolder(folder: Folder, specialFolders: SpecialFolders | null): boolean {
  const role = folderRole(folder.name, folder.attributes)
  if (role !== null && SYSTEM_ROLES.has(role)) return true
  if (!specialFolders) return false
  return folder.name === specialFolders.trash || folder.name === specialFolders.archive
}

export function folderLabel(folder: Folder): string {
  return folderDisplayName(folder.name, folderRole(folder.name, folder.attributes))
}

/** What the folder menu offers beyond the dialogs, where its caller can do it. */
export interface FolderMenuExtras {
  markAllRead?: (folder: Folder) => void
}

/** A folder's right-click items: Mark all as read, New folder…, Rename…, Delete all… or
 * Empty Trash…, Delete folder…, as its row in Settings offers them. A folder the server
 * made keeps only Delete all or Empty. */
export function folderMenuGroups(
  folder: Folder,
  specialFolders: SpecialFolders | null,
  dialogs: FolderDialogs,
  pending: boolean,
  extras: FolderMenuExtras = {},
): MenuAction[][] {
  const own = !isSystemFolder(folder, specialFolders)
  const empties = folderEmpties(folder, specialFolders)
  const { markAllRead } = extras
  const { order } = dialogs
  const place = isOwnFolder(folder) ? order.own.indexOf(folder.name) : -1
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
    [{ id: 'create', label: t('shell.folderDialogs.newFolderMenu'), icon: <FolderPlusIcon />, run: dialogs.create, disabled: pending }],
    own ? [{ id: 'rename', label: t('shell.folderDialogs.renameMenu'), icon: <FolderPenIcon />, run: () => dialogs.rename(folder), disabled: pending }] : [],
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
    [
      {
        id: 'deleteAll',
        label: empties ? t('shell.folderDialogs.emptyMenu', { folder: folderLabel(folder) }) : t('shell.folderDialogs.deleteAllMenu'),
        icon: <Trash2Icon />,
        run: () => dialogs.deleteAll(folder.name),
        disabled: pending || folder.exists === 0,
        // Emptying Trash or Spam can't be undone; Delete all moves to Trash, with Undo.
        destructive: empties,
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
  rename: (folder: Folder) => void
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
  const order = useFolderOrder(accountId, folders)
  const [createOpen, setCreateOpen] = useState(false)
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
    const outcome = await actions.createFolder('', newName.trim())
    if (outcome.ok) closeCreate(false)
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
            <DialogTitle>{t('shell.folderDialogs.newFolder')}</DialogTitle>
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
      setCreateOpen(true)
    },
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
