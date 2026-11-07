/**
 * System notifications for new INBOX mail (spec 014 US3, FR-008, research R4).
 *
 * `MailboxView` passes each live `inbox` event's message count to the returned
 * function, and the folder list's INBOX `exists` as `inboxExists`: that is the
 * baseline the events are compared with (with INBOX open, the first event after load
 * is already the new mail), followed on each refetch while no burst is pending.
 * Without it, the first event's count is the baseline. While the tab is hidden and the setting
 * is on (and permitted), increases within `NEW_MAIL_BURST_MS` of the first are one
 * burst (data-model.md "Arrival burst"): one message → INBOX's newest row is fetched
 * for sender and subject; several → "N new messages". Every notification carries the
 * account's tag, so a second tab replaces it rather than adding one. Clicking focuses
 * the tab and opens the message (or INBOX).
 */
import { useCallback, useEffect, useRef } from 'react'
import { listMessages } from '@/lib/api'
import { formatAddressName } from '@/lib/format-address'
import { decodeEncodedWords } from '@/lib/mime'
import { notificationsActive } from '@/lib/notification-setting'

/** Opens what a notification points at; asks "Discard draft?" first when compose has content. */
export interface OpenMessageApi {
  /** Opens `folder` and the message `uid` in it, if the folder still has `uidValidity`. */
  openMessage: (folder: string, uid: number, uidValidity: number) => void
  openFolder: (folder: string) => void
}

export const NEW_MAIL_BURST_MS = 2000
const INBOX = 'INBOX'

export function newMailTag(accountId: string): string {
  return `imapio-new-mail-${accountId}`
}

export function useNewMailNotifications(
  accountId: string,
  targets: OpenMessageApi,
  inboxExists: number | null = null,
): (messages: number) => void {
  // Clicks come long after the render that set them up: always use the latest.
  const targetsRef = useRef(targets)
  useEffect(() => {
    targetsRef.current = targets
  })
  const lastCount = useRef<number | null>(null)
  const pending = useRef(0)
  const timer = useRef<ReturnType<typeof setTimeout> | null>(null)
  const mounted = useRef(false)

  useEffect(() => {
    if (inboxExists === null || timer.current !== null) return
    lastCount.current = inboxExists
  }, [inboxExists])

  useEffect(() => {
    mounted.current = true
    return () => {
      mounted.current = false
      if (timer.current !== null) clearTimeout(timer.current)
      timer.current = null
      pending.current = 0
    }
  }, [])

  const show = useCallback(
    (title: string, body: string | undefined, onClick: () => void) => {
      const notification = new Notification(title, { body, tag: newMailTag(accountId) })
      notification.onclick = () => {
        window.focus()
        notification.close()
        onClick()
      }
    },
    [accountId],
  )

  const flush = useCallback(() => {
    timer.current = null
    const count = pending.current
    pending.current = 0
    if (count === 0 || !mounted.current || !document.hidden || !notificationsActive()) return
    const openInbox = () => targetsRef.current.openFolder(INBOX)
    if (count > 1) {
      show(`${count} new messages`, undefined, openInbox)
      return
    }
    listMessages(accountId, INBOX, { limit: 1, deferPreviews: true })
      .then(({ messages, uidValidity }) => {
        if (!mounted.current) return
        const newest = messages[0]
        if (!newest) {
          show('New message', undefined, openInbox)
          return
        }
        const sender = newest.envelope.from[0]
        show(
          sender ? formatAddressName(sender) : 'New message',
          decodeEncodedWords(newest.envelope.subject),
          () => targetsRef.current.openMessage(INBOX, newest.uid, uidValidity),
        )
      })
      .catch((err: unknown) => {
        console.warn('New mail notification: fetching the newest message failed', err)
        if (mounted.current) show('New message', undefined, openInbox)
      })
  }, [accountId, show])

  return useCallback(
    (messages: number) => {
      const previous = lastCount.current
      lastCount.current = messages
      if (previous === null || messages <= previous) return
      if (!document.hidden || !notificationsActive()) return
      pending.current += messages - previous
      if (timer.current === null) timer.current = setTimeout(flush, NEW_MAIL_BURST_MS)
    },
    [flush],
  )
}
