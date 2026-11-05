/**
 * `DeleteAllDialog` confirms and runs Delete all for one folder (specs/023 contracts/ui.md
 * "Delete all and Empty"): Empty in Trash and Spam (permanent), Delete all elsewhere (to
 * Trash, or permanent when the account has none). The count is the folder's `exists`; the
 * request carries its `uidValidity` and `uidNext`, so only the messages there when the
 * person confirmed are touched. A move to Trash has Undo, which moves the same messages
 * back in one request. Used by the list header, Settings → Folders and the select-all
 * prompt.
 *
 * `AlertDialogAction` is a plain button here and doesn't close the dialog: `open` is the
 * caller's, closed through `onOpenChange` on success.
 */
import { useRef, useState, type RefObject } from 'react'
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
import { Notice } from '@/components/ui/notice'
import { useNotify } from '@/context/notify-context'
import { deleteAll, isUidValidityChanged, moveUids } from '@/lib/api'
import type { Folder, MovedUids, SpecialFolders } from '@/lib/api-types'
import { folderDisplayName, folderEmpties, folderRole } from '@/lib/folder-role'
import { formatCount, formatMessages } from '@/lib/format-count'
import { describeActionError } from '@/components/message-list/helpers'

export interface DeleteAllDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  accountId: string
  /** The folder as the folder list has it: name, `exists`, `uidValidity`, `uidNext`. */
  folder: Folder | null
  specialFolders?: SpecialFolders | null
  /** Delete all (or its Undo) succeeded: the caller reloads what shows the folder. */
  onDeleted?: () => void
  /** The folder's numbering changed: the folder list is fetched again, so Retry takes
   * the new snapshot. */
  onFoldersChanged?: () => void
  /** Where focus lands after a delete: its trigger may just have been disabled at 0 messages.
   * Cancel still goes back to the trigger. */
  focusAfterDeleted?: RefObject<HTMLElement | null>
}

export function DeleteAllDialog({
  open,
  onOpenChange,
  accountId,
  folder,
  specialFolders,
  onDeleted,
  onFoldersChanged,
  focusAfterDeleted,
}: DeleteAllDialogProps) {
  const notify = useNotify()
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const deleted = useRef(false)
  // The folder stays named while the dialog animates closed after its caller let go.
  const [kept, setKept] = useState(folder)
  if (folder !== null && folder !== kept) setKept(folder)
  const target = folder ?? kept
  // A fresh opening starts without the last one's error.
  const [wasOpen, setWasOpen] = useState(open)
  if (open !== wasOpen) {
    setWasOpen(open)
    if (open) setError(null)
  }

  if (target === null) return null

  const name = folderDisplayName(target.name, folderRole(target.name, target.attributes))
  const empties = folderEmpties(target, specialFolders)
  const permanent = empties || !specialFolders?.trash
  const count = formatMessages(target.exists)

  function handleOpenChange(next: boolean) {
    if (pending) return
    deleted.current = false
    onOpenChange(next)
  }

  /** Moves `moved` back to `folderName`; on failure, a danger message with Retry. */
  async function undo(moved: MovedUids, folderName: string): Promise<void> {
    const startedAt = Date.now()
    try {
      await moveUids(accountId, moved, folderName)
      onDeleted?.()
      onFoldersChanged?.()
    } catch (err) {
      console.warn('delete all: undo failed', err)
      const stale = isUidValidityChanged(err)
      if (stale) onFoldersChanged?.()
      notify({
        tone: 'danger',
        text: 'Not moved back',
        startedAt,
        action: stale ? undefined : { label: 'Retry', onAction: () => undo(moved, folderName) },
      })
    }
  }

  async function handleConfirm() {
    if (target === null) return
    const startedAt = Date.now()
    setPending(true)
    setError(null)
    try {
      const folderName = target.name
      const { count: done, result, moved } = await deleteAll(accountId, folderName, {
        uidValidity: target.uidValidity,
        uidNext: target.uidNext,
      })
      deleted.current = true
      onOpenChange(false)
      onDeleted?.()
      notify({
        tone: 'neutral',
        text: result === 'moved' ? `Moved ${formatCount(done)} to Trash` : `Deleted ${formatMessages(done)}`,
        startedAt,
        action: moved && done > 0 ? { label: 'Undo', onAction: () => undo(moved, folderName) } : undefined,
      })
    } catch (err) {
      setError(describeActionError(err))
      if (isUidValidityChanged(err)) onFoldersChanged?.()
    } finally {
      setPending(false)
    }
  }

  return (
    <AlertDialog open={open} onOpenChange={handleOpenChange}>
      <AlertDialogContent finalFocus={() => (deleted.current ? (focusAfterDeleted?.current ?? true) : true)}>
        <AlertDialogHeader>
          <AlertDialogTitle>{empties ? `Empty ${name}?` : `Delete all in ${name}?`}</AlertDialogTitle>
          <AlertDialogDescription>
            {permanent ? `${count} will be deleted permanently.` : `${count} will move to Trash.`}
          </AlertDialogDescription>
        </AlertDialogHeader>
        {error && <Notice tone="danger">{error}</Notice>}
        <AlertDialogFooter>
          <AlertDialogCancel disabled={pending}>Cancel</AlertDialogCancel>
          <AlertDialogAction variant="destructive" disabled={pending} focusableWhenDisabled onClick={() => void handleConfirm()}>
            {pending ? 'Deleting…' : error ? 'Retry' : empties ? 'Empty' : 'Delete all'}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}
