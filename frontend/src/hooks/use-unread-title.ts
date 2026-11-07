/**
 * The tab title shows the shown account's INBOX unread count:
 * "(N) Imapio", plain "Imapio" at 0 and once the mailbox unmounts.
 */
import { useEffect } from 'react'

export const APP_TITLE = 'Imapio'

export function unreadTitle(unseen: number): string {
  return unseen > 0 ? `(${unseen}) ${APP_TITLE}` : APP_TITLE
}

export function useUnreadTitle(unseen: number) {
  useEffect(() => {
    document.title = unreadTitle(unseen)
  }, [unseen])

  useEffect(
    () => () => {
      document.title = APP_TITLE
    },
    [],
  )
}
