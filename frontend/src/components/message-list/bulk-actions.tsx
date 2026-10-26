/** Confirmation dialogs for row and bulk actions: Empty trash, and the large bulk
 * move/delete confirmation. Results go to the bottom message (`useNotify`). */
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
import { Link } from 'react-router'
import type { Folder } from '@/lib/api-types'
import { displayFolderName } from './helpers'

export interface EmptyTrashDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  pending: boolean
  error: string | null
  onConfirm: () => void
}

export function EmptyTrashDialog({ open, onOpenChange, pending, error, onConfirm }: EmptyTrashDialogProps) {
  return (
    <AlertDialog open={open} onOpenChange={onOpenChange}>
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>Empty trash?</AlertDialogTitle>
          <AlertDialogDescription>This can&apos;t be undone.</AlertDialogDescription>
        </AlertDialogHeader>
        {error && (
          <div role="alert" className="rounded-lg bg-destructive/10 p-3 text-sm text-destructive">
            {error}
          </div>
        )}
        <AlertDialogFooter>
          <AlertDialogCancel disabled={pending}>Cancel</AlertDialogCancel>
          <AlertDialogAction
            variant="destructive"
            disabled={pending}
            onClick={onConfirm}
          >
            {pending ? 'Emptying…' : 'Empty trash'}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}

export interface LargeBulkActionDialogProps {
  pendingAction: { kind: 'move' | 'delete'; destFolder?: string } | null
  selectionSize: number
  /** Every folder, for the destination's display name. */
  folders?: Folder[] | null
  bulkPending: boolean
  /** The selection is every loaded row and the folder holds more than are loaded. */
  loadedOnly?: boolean
  /** The open folder's server name, for the "loaded only" line. */
  folder?: string | null
  onCancel: () => void
  onConfirm: () => void
}

/** Gate in front of `handleBulkAction`'s 'move'/'delete' kinds above
 * `LARGE_BULK_ACTION_THRESHOLD` targets (`requestBulkAction`) — Empty Trash
 * already gets a confirmation for a comparable-or-lesser blast radius; a
 * large bulk move/delete previously fired from one icon click with none. */
export function LargeBulkActionDialog({
  pendingAction,
  selectionSize,
  folders,
  bulkPending,
  loadedOnly = false,
  folder = null,
  onCancel,
  onConfirm,
}: LargeBulkActionDialogProps) {
  const isDelete = pendingAction?.kind === 'delete'
  const showLoadedOnly = isDelete && loadedOnly && folder !== null
  const folderName = folder === null ? '' : displayFolderName(folder, folders)
  return (
    <AlertDialog
      open={pendingAction !== null}
      onOpenChange={(open) => {
        if (!open) onCancel()
      }}
    >
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>
            {isDelete
              ? showLoadedOnly
                ? `Delete the ${selectionSize} loaded messages?`
                : selectionSize === 1
                  ? 'Delete 1 message?'
                  : `Delete ${selectionSize} messages?`
              : `Move ${selectionSize} messages to ${displayFolderName(pendingAction?.destFolder ?? '', folders)}?`}
          </AlertDialogTitle>
          {showLoadedOnly && (
            <AlertDialogDescription>
              Not every message in {folderName}. To empty the folder:{' '}
              <Link
                to="/settings/folders"
                onClick={onCancel}
                className="font-medium text-foreground underline underline-offset-4"
              >
                Delete all in {folderName}
              </Link>
            </AlertDialogDescription>
          )}
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel disabled={bulkPending}>Cancel</AlertDialogCancel>
          <AlertDialogAction
            variant={isDelete ? 'destructive' : 'default'}
            disabled={bulkPending}
            onClick={onConfirm}
          >
            {bulkPending ? 'Applying…' : isDelete ? 'Delete' : 'Move'}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}

export interface ConfirmDeleteDialogProps {
  open: boolean
  onCancel: () => void
  onConfirm: () => void
}

/** One message's move to Trash, with confirm delete "always" (spec 020 R11). */
export function ConfirmDeleteDialog({ open, onCancel, onConfirm }: ConfirmDeleteDialogProps) {
  return (
    <AlertDialog
      open={open}
      onOpenChange={(next) => {
        if (!next) onCancel()
      }}
    >
      <AlertDialogContent size="sm">
        <AlertDialogHeader>
          <AlertDialogTitle>Delete message?</AlertDialogTitle>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel>Cancel</AlertDialogCancel>
          <AlertDialogAction variant="destructive" onClick={onConfirm}>
            Delete
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}
