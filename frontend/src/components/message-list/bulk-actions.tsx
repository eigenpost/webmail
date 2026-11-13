/** Confirmation dialogs for row and bulk actions: one message's delete, and the large
 * bulk move/delete confirmation. Results go to the bottom message (`useNotify`). Delete
 * all / Empty is `components/delete-all-dialog.tsx`. */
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
import type { Folder } from '@/lib/api-types'
import { formatCount } from '@/lib/format-count'
import { displayFolderName } from './helpers'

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
  /** The "loaded only" line's link: Delete all for the folder instead. */
  onDeleteAll?: () => void
}

/** Gate in front of `handleBulkAction`'s 'move'/'delete' kinds above
 * `LARGE_BULK_ACTION_THRESHOLD` targets (`requestBulkAction`) — Delete all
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
  onDeleteAll,
}: LargeBulkActionDialogProps) {
  const isDelete = pendingAction?.kind === 'delete'
  const showLoadedOnly = isDelete && loadedOnly && folder !== null && onDeleteAll !== undefined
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
              <Button
                type="button"
                variant="link"
                onClick={onDeleteAll}
                className="h-auto p-0 font-medium text-foreground underline underline-offset-4"
              >
                Delete all in {folderName}
              </Button>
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

/** One message's move to Trash, with confirm delete "always". */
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

/** One message's permanent delete from Trash. Asks whatever confirm delete says: no Undo. */
export function ConfirmPermanentDeleteDialog({
  open,
  count = 1,
  onCancel,
  onConfirm,
}: ConfirmDeleteDialogProps & { count?: number }) {
  return (
    <AlertDialog
      open={open}
      onOpenChange={(next) => {
        if (!next) onCancel()
      }}
    >
      <AlertDialogContent size="sm">
        <AlertDialogHeader>
          <AlertDialogTitle>
            {count === 1 ? 'Delete this message forever?' : `Delete ${formatCount(count)} messages forever?`}
          </AlertDialogTitle>
          <AlertDialogDescription>This can&apos;t be undone.</AlertDialogDescription>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel>Cancel</AlertDialogCancel>
          <AlertDialogAction variant="destructive" onClick={onConfirm}>
            Delete forever
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}
