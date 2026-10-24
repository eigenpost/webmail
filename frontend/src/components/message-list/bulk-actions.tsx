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
  onCancel,
  onConfirm,
}: LargeBulkActionDialogProps) {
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
            {pendingAction?.kind === 'delete'
              ? `Delete ${selectionSize} messages?`
              : `Move ${selectionSize} messages to ${displayFolderName(pendingAction?.destFolder ?? '', folders)}?`}
          </AlertDialogTitle>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel disabled={bulkPending}>Cancel</AlertDialogCancel>
          <AlertDialogAction
            variant={pendingAction?.kind === 'delete' ? 'destructive' : 'default'}
            disabled={bulkPending}
            onClick={onConfirm}
          >
            {bulkPending ? 'Applying…' : pendingAction?.kind === 'delete' ? 'Delete' : 'Move'}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}
