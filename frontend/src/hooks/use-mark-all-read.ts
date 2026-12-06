/**
 * Mark all as read: every unread message in a folder, in one server action, with Undo
 * for exactly the messages it marked. Mail that arrives meanwhile stays unread (the
 * folder's `uidNext` is the line).
 */
import { useNotify } from '@eigenpost/ui/lib/notify'
import { t } from '@/i18n'
import { ApiError, markAllRead, setFlagsUids } from '@/lib/api'
import type { Folder } from '@eigenpost/api/types'

function describe(err: unknown, fallback: string): string {
  if (err instanceof ApiError) {
    switch (err.code) {
      case 'imap_unavailable':
        return t('shell.markAllRead.serverUnreachable')
      case 'reauth_required':
        return t('shell.markAllRead.passwordChanged')
      case 'not_found':
        return t('shell.markAllRead.folderNotFound')
      case 'uid_validity_changed':
        return t('shell.markAllRead.folderChanged')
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
      notify({ tone: 'danger', text: describe(err, t('shell.markAllRead.undoFailed')), startedAt })
    }
  }

  return async (folder) => {
    const startedAt = Date.now()
    try {
      const result = await markAllRead(accountId, folder.name, { uidValidity: folder.uidValidity, uidNext: folder.uidNext })
      onChanged(folder.name, true)
      if (result.count === 0) {
        notify({ tone: 'neutral', text: t('shell.markAllRead.nothingUnread'), startedAt })
        return
      }
      const uids = result.uids
      notify({
        tone: 'success',
        text: t('shell.markAllRead.marked', { count: result.count }),
        startedAt,
        action: uids ? { label: t('notices.undo'), onAction: () => undo(folder, uids) } : undefined,
      })
    } catch (err) {
      notify({ tone: 'danger', text: describe(err, t('shell.markAllRead.failed')), startedAt })
    }
  }
}
