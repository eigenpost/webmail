/** Banners and confirmation dialogs for row and bulk actions: undo, bulk errors and
 * per-target failures, Empty trash, and the large bulk move/delete confirmation. */
import type { BulkActionResultItem } from '@/lib/api-types'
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
import { describeUndoBanner } from './helpers'
import type { PendingBulkUndo, PendingUndo } from './types'

/** role="status" (not "alert"): this is a success confirmation, not an error — but
 * it's still the only feedback a successful archive/delete/bulk-move gives, so a
 * screen-reader user needs it announced too, the same way `actionError` and
 * `bulkFailures` already are via role="alert". */
export function UndoBanner({ undo, onUndo }: { undo: PendingUndo | PendingBulkUndo; onUndo: () => void }) {
  return (
    <div role="status" className="flex items-center justify-between gap-2 border-b bg-muted/50 p-2 text-xs">
      <span>{describeUndoBanner(undo)}</span>
      {/* No reliable UID to move back with (server lacks UIDPLUS) — omit Undo
          rather than offer a button that can't work correctly. */}
      {(undo.type === 'single' ? undo.uidInDestFolder !== null : undo.items.length > 0) && (
        <Button type="button" variant="outline" size="xs" onClick={onUndo}>
          Undo
        </Button>
      )}
    </div>
  )
}

export interface BulkFailuresProps {
  failures: BulkActionResultItem[]
  selectionSize: number
  /** Best-effort label for a failed target (its subject, or `folder #uid`). */
  findMessageLabel: (targetFolder: string, uid: number) => string
  onDismiss: () => void
}

/** The last bulk request's per-target failures (FR-018). */
export function BulkFailures({ failures, selectionSize, findMessageLabel, onDismiss }: BulkFailuresProps) {
  return (
    <div role="alert" className="flex flex-col gap-1 border-b bg-destructive/10 p-2 text-xs text-destructive">
      <div className="flex items-center justify-between gap-2">
        <span className="font-medium">
          {failures.length} of {selectionSize} selected messages couldn&apos;t be updated:
        </span>
        <button
          type="button"
          onClick={onDismiss}
          className="shrink-0 text-destructive/80 hover:text-destructive"
        >
          Dismiss
        </button>
      </div>
      <ul className="flex flex-col gap-0.5">
        {failures.map((failure) => (
          <li key={`${failure.folder}:${failure.uid}`} className="truncate">
            {findMessageLabel(failure.folder, failure.uid)} — {failure.error}
          </li>
        ))}
      </ul>
    </div>
  )
}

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
          <AlertDialogDescription>
            Every message in Trash is permanently deleted. This cannot be undone.
          </AlertDialogDescription>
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
              : `Move ${selectionSize} messages to ${pendingAction?.destFolder}?`}
          </AlertDialogTitle>
          <AlertDialogDescription>
            {pendingAction?.kind === 'delete'
              ? "They'll be moved to Trash. Undo is available right after, but not always (it depends on server support)."
              : 'Undo is available right after, but not always (it depends on server support).'}
          </AlertDialogDescription>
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
