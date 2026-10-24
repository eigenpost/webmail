/**
 * `CopyToFolderDialog` lets a person file a copy of one message into another folder
 * without removing it from where it already is (User Story 4, FR-013,
 * `specs/006-search-and-folder-management-frontend`). Follows the same
 * `Dialog`-wrapping-a-small-form-with-pending/error-state pattern as
 * `add-account-dialog.tsx`. A successful copy closes the dialog and reports "Copied to
 * {folder}" in the bottom message (spec 014, contracts/notices.md); a failure stays in
 * the open dialog.
 *
 * The destination list is populated from `folders` — the same `Folder[]` `App.tsx`
 * already fetches via its one shared `useFolders` call, passed down as a prop rather
 * than re-fetched here (research.md §8). The folder the message already lives in is
 * excluded from the destination list: copying a message into the folder it's already
 * in isn't a meaningful action (spec.md's Edge Cases), so this dialog prevents it by
 * construction instead of sending a confusing request.
 */
import { useId, useState, type FormEvent } from 'react'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Label } from '@/components/ui/label'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { useNotify } from '@/context/notify-context'
import { ApiError, copyMessage, isUidValidityChanged } from '@/lib/api'
import type { Folder } from '@/lib/api-types'
import { folderDisplayName, folderRole } from '@/lib/folder-role'

export interface CopyToFolderDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  accountId: string
  /** The folder the message currently lives in — excluded from the destination list
   * below and passed as `copyMessage`'s source `folder` argument. */
  folder: string
  uid: number
  /** `folder`'s UIDVALIDITY when `uid` was listed, sent with the copy (specs/012). */
  uidValidity?: number
  /** The copy was refused with `uid_validity_changed`: the folder needs reloading. */
  onUidValidityChanged?: () => void
  /** The full account-wide folder list (research.md §8) — `null`/empty is treated as
   * "no destinations available yet" (e.g. `App.tsx` hasn't threaded this prop through
   * to the caller yet, or the shared `useFolders` call hasn't resolved), not an error. */
  folders: Folder[] | null
  /** Called after a successful copy, with the destination folder and the copy's new
   * UID there (nullable — same UIDPLUS-availability contract as `moveMessage`). */
  onCopied?: (result: { destFolder: string; newUid: number | null }) => void
}

type CopyState =
  | { status: 'idle' }
  | { status: 'pending' }
  | { status: 'error'; message: string }

function describeCopyError(err: unknown): string {
  if (err instanceof ApiError) {
    switch (err.code) {
      case 'imap_unavailable':
        return 'Server unreachable'
      case 'reauth_required':
        return 'Sign in again'
      case 'not_found':
        return 'Message not found'
      case 'uid_validity_changed':
        return 'Folder changed'
      default:
        return err.message || 'Could not copy this message.'
    }
  }
  return err instanceof Error ? err.message : 'Could not copy this message.'
}

export function CopyToFolderDialog({
  open,
  onOpenChange,
  accountId,
  folder,
  uid,
  uidValidity,
  onUidValidityChanged,
  folders,
  onCopied,
}: CopyToFolderDialogProps) {
  const [destFolder, setDestFolder] = useState('')
  const [state, setState] = useState<CopyState>({ status: 'idle' })
  const formId = useId()
  const notify = useNotify()

  // Copying a message into the folder it's already in isn't a meaningful action
  // (spec.md's Edge Cases) — excluded here rather than left for the server to reject.
  const destinations = (folders ?? [])
    .filter((candidate) => candidate.name !== folder)
    .map((candidate) => ({
      value: candidate.name,
      label: folderDisplayName(candidate.name, folderRole(candidate.name, candidate.attributes)),
    }))

  function handleOpenChange(nextOpen: boolean) {
    if (!nextOpen) {
      setDestFolder('')
      setState({ status: 'idle' })
    }
    onOpenChange(nextOpen)
  }

  async function handleCopy(event?: FormEvent) {
    event?.preventDefault()
    if (!destFolder) return
    const startedAt = Date.now()
    setState({ status: 'pending' })
    try {
      const result = await copyMessage(accountId, folder, uid, destFolder, uidValidity)
      onCopied?.({ destFolder, newUid: result.newUid })
      handleOpenChange(false)
      const label = destinations.find((candidate) => candidate.value === destFolder)?.label ?? destFolder
      notify({ tone: 'success', text: `Copied to ${label}`, startedAt })
    } catch (err) {
      setState({ status: 'error', message: describeCopyError(err) })
      if (isUidValidityChanged(err)) onUidValidityChanged?.()
    }
  }

  const pending = state.status === 'pending'
  const noDestinationsAvailable = destinations.length === 0

  return (
    <Dialog open={open} onOpenChange={handleOpenChange}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Copy to folder</DialogTitle>
        </DialogHeader>

        {state.status === 'error' && (
          <div role="alert" className="rounded-lg bg-destructive/10 p-3 text-sm text-destructive">
            {state.message}
          </div>
        )}

        <form id={formId} onSubmit={(event) => void handleCopy(event)} className="flex flex-col gap-1.5">
          <Label htmlFor={`${formId}-dest-folder`}>Destination folder</Label>
          {noDestinationsAvailable ? (
            <p className="text-sm text-muted-foreground">No other folders are available to copy into.</p>
          ) : (
            <Select
              value={destFolder}
              onValueChange={(value) => setDestFolder(value ?? '')}
              items={destinations}
              disabled={pending}
            >
              <SelectTrigger id={`${formId}-dest-folder`} className="w-full">
                <SelectValue placeholder="Choose a folder…" />
              </SelectTrigger>
              <SelectContent>
                {destinations.map((candidate) => (
                  <SelectItem key={candidate.value} value={candidate.value} title={candidate.value}>
                    <span className="truncate">{candidate.label}</span>
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          )}
        </form>

        <DialogFooter>
          <Button type="submit" form={formId} disabled={pending || !destFolder || noDestinationsAvailable}>
            {pending ? 'Copying…' : 'Copy'}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
