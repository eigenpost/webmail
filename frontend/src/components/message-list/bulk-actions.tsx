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
} from '@eigenpost/ui/components/alert-dialog'
import { Button } from '@eigenpost/ui/components/button'
import type { Folder } from '@eigenpost/api/types'
import { useT } from '@/i18n'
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
  const t = useT()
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
                ? t('list.bulkActions.deleteLoaded', { count: selectionSize })
                : t('list.bulkActions.deleteCount', { count: selectionSize })
              : t('list.bulkActions.moveCount', {
                  count: selectionSize,
                  folder: displayFolderName(pendingAction?.destFolder ?? '', folders),
                })}
          </AlertDialogTitle>
          {showLoadedOnly && (
            <AlertDialogDescription>
              {t('list.bulkActions.notEvery', { folder: folderName })}{' '}
              <Button
                type="button"
                variant="link"
                onClick={onDeleteAll}
                className="h-auto p-0 font-medium text-foreground underline underline-offset-4"
              >
                {t('list.bulkActions.deleteAllIn', { folder: folderName })}
              </Button>
            </AlertDialogDescription>
          )}
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel disabled={bulkPending}>{t('common.cancel')}</AlertDialogCancel>
          <AlertDialogAction
            variant={isDelete ? 'destructive' : 'default'}
            disabled={bulkPending}
            onClick={onConfirm}
          >
            {bulkPending
              ? t('list.bulkActions.applying')
              : isDelete
                ? t('common.delete')
                : t('list.bulkActions.move')}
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
  const t = useT()
  return (
    <AlertDialog
      open={open}
      onOpenChange={(next) => {
        if (!next) onCancel()
      }}
    >
      <AlertDialogContent size="sm">
        <AlertDialogHeader>
          <AlertDialogTitle>{t('list.bulkActions.deleteMessage')}</AlertDialogTitle>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel>{t('common.cancel')}</AlertDialogCancel>
          <AlertDialogAction variant="destructive" onClick={onConfirm}>
            {t('common.delete')}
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
  const t = useT()
  return (
    <AlertDialog
      open={open}
      onOpenChange={(next) => {
        if (!next) onCancel()
      }}
    >
      <AlertDialogContent size="sm">
        <AlertDialogHeader>
          <AlertDialogTitle>{t('list.bulkActions.deleteForever', { count })}</AlertDialogTitle>
          <AlertDialogDescription>{t('list.bulkActions.cantBeUndone')}</AlertDialogDescription>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel>{t('common.cancel')}</AlertDialogCancel>
          <AlertDialogAction variant="destructive" onClick={onConfirm}>
            {t('list.bulkActions.deleteForeverConfirm')}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}
