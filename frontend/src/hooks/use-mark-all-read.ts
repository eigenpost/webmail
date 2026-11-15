/**
 * Mark all as read: every unread message in a folder, in one server action, with Undo
 * for exactly the messages it marked. Mail that arrives meanwhile stays unread (the
 * folder's `uidNext` is the line).
 */
import { useNotify } from '@/context/notify-context'
import { ApiError, markAllRead, setFlagsUids } from '@/lib/api'
import type { Folder } from '@/lib/api-types'
import { formatCount } from '@/lib/format-count'

function describe(err: unknown, fallback: string): string {
  if (err instanceof ApiError) {
    switch (err.code) {
      case 'imap_unavailable':
        return 'Server unreachable'
      case 'reauth_required':
        return 'Password changed'
      case 'not_found':
        return 'Folder not found'
      case 'uid_validity_changed':
        return 'Folder changed'
    }
  }
  return fallback
}

/** `onChanged` runs after the server changed `folder`'s read state: `uids` are the
 * ranges it touched, absent when it was the whole folder. */
export function useMarkAllRead({
  accountId,
  onChanged,
}: {
  accountId: string
  onChanged: (folder: string, read: boolean, uids?: [number, number][]) => void
}): (folder: Folder) => Promise<void> {
  const notify = useNotify()

  async function undo(folder: Folder, uids: [number, number][]) {
    const startedAt = Date.now()
    try {
      await setFlagsUids(accountId, folder.name, { uidValidity: folder.uidValidity, uids, add: [], remove: ['\\Seen'] })
      onChanged(folder.name, false, uids)
    } catch (err) {
      notify({ tone: 'danger', text: describe(err, "Couldn't undo"), startedAt })
    }
  }

  return async (folder) => {
    const startedAt = Date.now()
    try {
      const result = await markAllRead(accountId, folder.name, { uidValidity: folder.uidValidity, uidNext: folder.uidNext })
      onChanged(folder.name, true)
      if (result.count === 0) {
        notify({ tone: 'neutral', text: 'Nothing unread', startedAt })
        return
      }
      const uids = result.uids
      notify({
        tone: 'success',
        text: `Marked ${formatCount(result.count)} as read`,
        startedAt,
        action: uids ? { label: 'Undo', onAction: () => undo(folder, uids) } : undefined,
      })
    } catch (err) {
      notify({ tone: 'danger', text: describe(err, "Couldn't mark as read"), startedAt })
    }
  }
}
