/**
 * The tab title shows the shown account's INBOX unread count:
 * "(N) Imapio", plain "Imapio" at 0 and once the mailbox unmounts.
 */
import { useEffect } from 'react'
import { brand } from '@/lib/brand'

export function unreadTitle(unseen: number): string {
  return unseen > 0 ? `(${unseen}) ${brand.name}` : brand.name
}

export function useUnreadTitle(unseen: number) {
  useEffect(() => {
    document.title = unreadTitle(unseen)
  }, [unseen])

  useEffect(
    () => () => {
      document.title = brand.name
    },
    [],
  )
}
