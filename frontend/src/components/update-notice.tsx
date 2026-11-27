/**
 * Offers a newer version once it has installed. It never reloads by itself: the person picks the
 * moment, and Reload saves every open compose first so nothing being written is lost.
 */
import { useEffect } from 'react'
import { useNotify } from '@/context/notify-context'
import { useT } from '@/i18n'
import { applyUpdate, useWaitingUpdate } from '@/lib/sw-register'
import { saveOpenDraftsForUpdate, writeReopenDrafts } from '@/lib/update-drafts'

export function UpdateNotice() {
  const waiting = useWaitingUpdate()
  const notify = useNotify()
  const t = useT()

  useEffect(() => {
    if (!waiting) return
    const reloadAction = { label: t('notices.update.reload'), onAction: reload }
    async function reload() {
      const result = await saveOpenDraftsForUpdate()
      if (!result.saved) {
        // The page stays as it is; Reload here tries the saves again.
        notify({ tone: 'danger', text: t('shell.mailbox.draftNotSaved'), action: reloadAction })
        return
      }
      writeReopenDrafts(result.reopen)
      applyUpdate()
    }
    return notify({ tone: 'neutral', text: t('notices.update.available'), persistent: true, action: reloadAction })
  }, [waiting, notify, t])

  return null
}
