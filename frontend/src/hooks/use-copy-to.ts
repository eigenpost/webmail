/**
 * Copy to: files a copy of one message in another folder, leaving it where it is. A
 * folder submenu, as Move to is; the result is the bottom message.
 */
import type { ReactNode } from 'react'
import { useNotify } from '@/context/notify-context'
import type { PaneAction } from '@/components/pane-action'
import { ApiError, copyMessage, isUidValidityChanged } from '@/lib/api'
import type { Folder } from '@/lib/api-types'
import { folderDisplayName, folderRole, type FolderRole } from '@/lib/folder-role'

function describeCopyError(err: unknown): string {
  if (err instanceof ApiError) {
    switch (err.code) {
      case 'imap_unavailable':
        return 'Server unreachable'
      case 'reauth_required':
        return 'Password changed'
      case 'not_found':
        return 'Message not found'
      case 'uid_validity_changed':
        return 'Folder changed'
      default:
        return err.message || "Couldn't copy this message"
    }
  }
  return "Couldn't copy this message"
}

const NO_COPY_ROLES = new Set<FolderRole | null>(['sent', 'drafts', 'trash', 'junk'])

/** The Copy to action for `uid` in `folder`; `null` with nowhere to copy to. */
export function useCopyTo({
  accountId,
  folder,
  uid,
  uidValidity,
  folders,
  icon,
  disabled,
  onUidValidityChanged,
}: {
  accountId: string
  folder: string | null
  uid: number | null
  uidValidity?: number
  folders: Folder[] | null | undefined
  icon: ReactNode
  disabled?: boolean
  onUidValidityChanged?: () => void
}): PaneAction | null {
  const notify = useNotify()
  // Not the folder it is already in, and not where a copy has no use: Sent and Drafts hold what the
  // person wrote, and a copy in Trash or Spam only clutters them (Delete and Report spam move it).
  const destinations = (folders ?? [])
    .filter((candidate) => candidate.name !== folder && !NO_COPY_ROLES.has(folderRole(candidate.name, candidate.attributes)))
    .map((candidate) => ({
      value: candidate.name,
      label: folderDisplayName(candidate.name, folderRole(candidate.name, candidate.attributes)),
    }))
  if (folder === null || uid === null || destinations.length === 0) return null

  async function copyTo(destFolder: string) {
    if (folder === null || uid === null) return
    const startedAt = Date.now()
    const label = destinations.find((candidate) => candidate.value === destFolder)?.label ?? destFolder
    try {
      await copyMessage(accountId, folder, uid, destFolder, uidValidity)
      notify({ tone: 'success', text: `Copied to ${label}`, startedAt })
    } catch (err) {
      notify({ tone: 'danger', text: describeCopyError(err), startedAt })
      if (isUidValidityChanged(err)) onUidValidityChanged?.()
    }
  }

  return {
    kind: 'folders',
    id: 'copy',
    label: 'Copy to',
    icon,
    disabled,
    destinations,
    onPick: (destFolder) => void copyTo(destFolder),
  }
}
