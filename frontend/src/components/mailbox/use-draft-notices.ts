import type { ComposeInitialValues } from '@/components/compose-view'
import { DEFAULT_NOTICE_MS, useNotify } from '@eigenpost/ui/lib/notify'
import { useT } from '@/i18n'
import { deleteDraft } from '@/lib/api'
import type { Folder } from '@eigenpost/api/types'
import { loadDraft } from '@/lib/draft-loader'
import { folderRole } from '@/lib/folder-role'
import { loadCancelledDraft } from '@/lib/scheduled-draft'

/** The notices a compose leaves behind as it closes: kept in Drafts, discarded with Undo, or taken
 * back out of the schedule. */
export function useDraftNotices({
  accountId,
  folders,
  openCompose,
  refetchFolders,
}: {
  accountId: string
  folders: Folder[] | null
  openCompose: (initialValues: ComposeInitialValues | undefined) => void
  refetchFolders: () => void
}) {
  const t = useT()
  const notify = useNotify()

  /** After a compose with a saved draft closes (not sent, not discarded): says it is in
   * Drafts, so closing never feels like losing it, with Open to bring it back. */
  function noteDraftKept(uid: number | undefined) {
    if (uid === undefined) return
    const drafts = folders?.find((folder) => folderRole(folder.name, folder.attributes) === 'drafts')
    notify({
      tone: 'neutral',
      text: t('shell.mailbox.savedToDrafts'),
      action:
        drafts === undefined
          ? undefined
          : {
              label: t('shell.mailbox.open'),
              onAction: () => {
                loadDraft(accountId, drafts.name, uid, undefined)
                  .then((values) => openCompose(values))
                  .catch((err: unknown) => {
                    console.warn('Opening the draft failed', err)
                    notify({ tone: 'danger', text: t('shell.mailbox.draftNotOpened') })
                  })
              },
            },
    })
  }

  /** Discard of a saved draft: compose is already closed; the draft stays in Drafts while
   * the message offers Undo, then is deleted. Undo reopens it (this account's only; one
   * the From picker moved elsewhere is just kept). Leaving the page first keeps it. */
  function discardDraft(draft: { accountId: string; uid: number }) {
    let undone = false
    const timer = window.setTimeout(() => {
      if (undone) return
      deleteDraft(draft.accountId, draft.uid)
        .catch((err: unknown) => console.warn('discard: draft not deleted', err))
        .finally(() => refetchFolders())
    }, DEFAULT_NOTICE_MS)
    const drafts = folders?.find((folder) => folderRole(folder.name, folder.attributes) === 'drafts')
    notify({
      tone: 'neutral',
      text: t('shell.mailbox.draftDiscarded'),
      duration: DEFAULT_NOTICE_MS,
      action: {
        label: t('notices.undo'),
        onAction: () => {
          undone = true
          window.clearTimeout(timer)
          if (draft.accountId !== accountId || drafts === undefined) return
          loadDraft(accountId, drafts.name, draft.uid, undefined)
            .then((values) => openCompose(values))
            .catch((err: unknown) => {
              console.warn('Opening the draft failed', err)
              notify({ tone: 'danger', text: t('shell.mailbox.draftNotOpened') })
            })
        },
      },
    })
  }

  /** A message taken back out of the schedule is in Drafts as `uid`: open it in compose. Only
   * this account's; one sent from another account through From stays in that one's Drafts. */
  function reopenScheduledDraft(draft: { accountId: string; uid: number }) {
    refetchFolders()
    if (draft.accountId !== accountId) return
    loadCancelledDraft(accountId, draft.uid, folders)
      .then((values) => openCompose(values))
      .catch((err: unknown) => {
        console.warn('Opening the draft failed', err)
        notify({ tone: 'danger', text: t('shell.mailbox.draftNotOpened') })
      })
  }

  return { noteDraftKept, discardDraft, reopenScheduledDraft }
}
