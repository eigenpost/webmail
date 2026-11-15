/**
 * New-mail notifications and the tab total, for the signed-in person.
 *
 * One tab per browser does the work: the one holding the Web Lock `imapio-notifier`, taken
 * while notifications are on and the browser allows them. It alone opens the person's
 * new-mail stream, shows the system notifications and plays the sound, so one arrival is one
 * notification however many tabs are open. When it closes, the browser hands the lock to
 * another tab, which opens the stream in turn.
 *
 * Every tab shows the total in its title and icon. The holder shares it with the other tabs
 * over the BroadcastChannel `imapio-notifier`, and a tab that opens asks for the latest. The
 * tabs also tell each other when they have focus: Imapio focused in any tab means the person
 * is looking, and no notification shows.
 */
import { useCallback, useEffect, useMemo, useRef, useState, useSyncExternalStore } from 'react'
import { useNavigate } from 'react-router'
import { usePreferences } from '@/context/preferences-context'
import { useAccounts } from '@/hooks/use-accounts'
import type { AccountListItem } from '@/lib/api-types'
import { useBrand } from '@/lib/brand'
import { playChime } from '@/lib/chime'
import { folderDisplayName, folderRole } from '@/lib/folder-role'
import { readFolders } from '@/lib/mail-cache/store'
import { currentMailOpener, type MailTarget } from '@/lib/mail-opener'
import { mailPath } from '@/lib/mail-route'
import { decodeEncodedWords } from '@/lib/mime'
import { takeLegacySetting, useNotificationPermission } from '@/lib/notification-permission'
import {
  connectNotificationStream,
  type Arrived,
  type ArrivedMessage,
  type FolderCount,
} from '@/lib/notification-stream'
import { notifyFoldersOf, preferenceOf } from '@/lib/preferences'
import { readInboxUnread, showTabTotal, subscribeInboxUnread } from '@/lib/tab-badge'

const LOCK_NAME = 'imapio-notifier'
const CHANNEL_NAME = 'imapio-notifier'

type ChannelMessage =
  | { type: 'total'; userId: string; total: number }
  | { type: 'ask'; userId: string; tab: string }
  | { type: 'focus'; userId: string; tab: string; focused: boolean }

function parseChannelMessage(data: unknown): ChannelMessage | null {
  if (typeof data !== 'object' || data === null) return null
  const message = data as Record<string, unknown>
  if (typeof message.userId !== 'string') return null
  if (message.type === 'total' && typeof message.total === 'number') {
    return { type: 'total', userId: message.userId, total: message.total }
  }
  if (message.type === 'ask' && typeof message.tab === 'string') {
    return { type: 'ask', userId: message.userId, tab: message.tab }
  }
  if (message.type === 'focus' && typeof message.tab === 'string' && typeof message.focused === 'boolean') {
    return { type: 'focus', userId: message.userId, tab: message.tab, focused: message.focused }
  }
  return null
}

function isInbox(folder: string): boolean {
  return folder.toUpperCase() === 'INBOX'
}

function countKey(accountId: string, folder: string): string {
  return `${accountId}\n${isInbox(folder) ? 'INBOX' : folder}`
}

function locksSupported(): boolean {
  return typeof navigator !== 'undefined' && 'locks' in navigator
}

function newTabId(): string {
  return typeof crypto !== 'undefined' && 'randomUUID' in crypto
    ? crypto.randomUUID()
    : `${Date.now()}-${Math.random().toString(36).slice(2)}`
}

/** The folder's name as the folder list shows it, using its role from the cached list. */
async function folderLabel(accountId: string, folder: string): Promise<string> {
  const cached = await readFolders(accountId)
  const attributes = cached?.folders.find((f) => f.name === folder)?.attributes ?? []
  return folderDisplayName(folder, folderRole(folder, attributes))
}

function accountLabel(accounts: AccountListItem[] | null, accountId: string): string {
  const account = accounts?.find((a) => a.id === accountId)
  return account?.address ?? account?.imapUsername ?? ''
}

/** The line naming where mail went: the account, and the folder when it isn't the Inbox. */
async function whereLine(accounts: AccountListItem[] | null, messages: ArrivedMessage[]): Promise<string> {
  const accountIds = new Set(messages.map((m) => m.accountId))
  if (accountIds.size !== 1) return ''
  const accountId = messages[0].accountId
  const account = accountLabel(accounts, accountId)
  const folders = new Set(messages.map((m) => m.folder))
  if (folders.size !== 1 || isInbox(messages[0].folder)) return account
  const folder = await folderLabel(accountId, messages[0].folder)
  return account ? `${account} · ${folder}` : folder
}

interface Shown {
  title: string
  body: string
  tag: string
  target: MailTarget | null
}

async function notificationFor(arrived: Arrived, accounts: AccountListItem[] | null): Promise<Shown> {
  const { messages, count } = arrived
  const first: ArrivedMessage | undefined = messages[0]
  const where = await whereLine(accounts, messages)
  if (count === 1 && first) {
    const sender = first.from.name ? decodeEncodedWords(first.from.name) : first.from.email
    const subject = decodeEncodedWords(first.subject)
    return {
      title: sender || 'New message',
      body: [subject, where].filter(Boolean).join('\n'),
      tag: `imapio-new-mail-${first.accountId}-${first.folder}-${first.uid}`,
      target: { accountId: first.accountId, folder: first.folder, uid: first.uid, uidValidity: first.uidValidity },
    }
  }
  return {
    title: `${count} new messages`,
    body: where,
    tag: first ? `imapio-new-mail-burst-${first.accountId}-${first.folder}-${first.uid}` : 'imapio-new-mail-burst',
    target: first ? { accountId: first.accountId, folder: first.folder } : null,
  }
}

export function useNotifier(userId: string): void {
  const navigate = useNavigate()
  const { preferences, setPreference } = usePreferences()
  const enabled = preferenceOf(preferences, 'notifications')
  const sound = preferenceOf(preferences, 'notifySound')
  const permission = useNotificationPermission()
  const active = enabled && permission === 'granted'
  const { data: accounts, refetch: refetchAccounts } = useAccounts()
  const [tab] = useState(newTabId)
  const [lockHeld, setLockHeld] = useState(false)
  // Without Web Locks every tab holds; the per-message tags keep one notification.
  const holds = active && (lockHeld || !locksSupported())
  // The holder's latest counts per folder, empty until the stream sends them.
  const [counts, setCounts] = useState<ReadonlyMap<string, FolderCount> | null>(null)
  // The total the holder shared, in the other tabs.
  const [sharedTotal, setSharedTotal] = useState<number | null>(null)
  const focusedElsewhere = useRef(new Set<string>())
  const channel = useRef<BroadcastChannel | null>(null)

  // The old per-browser switch becomes the person's choice once.
  useEffect(() => {
    if (takeLegacySetting()) setPreference('notifications', true)
  }, [setPreference])

  // Counts only of folders still notified: a choice changed on another device drops its folder
  // at once rather than when the stream next says.
  const holderTotal = useMemo(() => {
    if (counts === null) return null
    let total = 0
    for (const { accountId, folder, unseen } of counts.values()) {
      const notified = notifyFoldersOf(preferences, accountId)
      if (notified.some((name) => countKey(accountId, name) === countKey(accountId, folder))) total += unseen
    }
    return total
  }, [counts, preferences])

  const total = active ? ((holds ? holderTotal : sharedTotal) ?? 0) : 0

  const post = useCallback((message: ChannelMessage) => {
    try {
      channel.current?.postMessage(message)
    } catch (err) {
      console.warn('Telling the other tabs failed', err)
    }
  }, [])

  // Read by the channel's listener and the stream's callbacks, which outlive renders.
  const latest = useRef({ holds, holderTotal, accounts, sound, navigate, refetchAccounts })
  useEffect(() => {
    latest.current = { holds, holderTotal, accounts, sound, navigate, refetchAccounts }
  })

  // The lock: held until this tab unmounts (sign-out, closing) or notifications go off.
  useEffect(() => {
    if (!active || !locksSupported()) return
    const controller = new AbortController()
    let release = () => {}
    const held = new Promise<void>((resolve) => {
      release = resolve
    })
    navigator.locks
      .request(LOCK_NAME, { signal: controller.signal }, () => {
        setLockHeld(true)
        return held
      })
      .catch((err: unknown) => {
        if (err instanceof DOMException && err.name === 'AbortError') return
        console.warn('Taking the notifier lock failed', err)
      })
    return () => {
      controller.abort()
      release()
      setLockHeld(false)
    }
  }, [active])

  // The channel, open in every tab.
  useEffect(() => {
    if (typeof BroadcastChannel === 'undefined') return
    const opened = new BroadcastChannel(CHANNEL_NAME)
    channel.current = opened
    const focused = (value: boolean) => post({ type: 'focus', userId, tab, focused: value })
    opened.onmessage = (event: MessageEvent) => {
      const message = parseChannelMessage(event.data)
      if (message === null || message.userId !== userId) return
      if (message.type === 'total') {
        if (!latest.current.holds) setSharedTotal(message.total)
      } else if (message.type === 'ask') {
        focused(document.hasFocus())
        const { holds: holding, holderTotal: shared } = latest.current
        if (holding && shared !== null) post({ type: 'total', userId, total: shared })
      } else if (message.focused) {
        focusedElsewhere.current.add(message.tab)
      } else {
        focusedElsewhere.current.delete(message.tab)
      }
    }
    post({ type: 'ask', userId, tab })
    focused(document.hasFocus())
    const onFocus = () => focused(true)
    const onBlur = () => focused(false)
    window.addEventListener('focus', onFocus)
    window.addEventListener('blur', onBlur)
    window.addEventListener('pagehide', onBlur)
    return () => {
      window.removeEventListener('focus', onFocus)
      window.removeEventListener('blur', onBlur)
      window.removeEventListener('pagehide', onBlur)
      focused(false)
      channel.current = null
      opened.close()
    }
  }, [userId, tab, post])

  // A new holder learns which tabs have focus, and shares the total.
  useEffect(() => {
    if (holds) post({ type: 'ask', userId, tab })
  }, [holds, post, userId, tab])

  useEffect(() => {
    if (holds && holderTotal !== null) post({ type: 'total', userId, total: holderTotal })
  }, [holds, holderTotal, post, userId])

  const showArrived = useCallback((arrived: Arrived) => {
    if (document.hasFocus() || focusedElsewhere.current.size > 0) return
    const { accounts: known, refetchAccounts: refetch } = latest.current
    if (arrived.messages.some((m) => !known?.some((a) => a.id === m.accountId))) refetch()
    void notificationFor(arrived, known).then(
      ({ title, body, tag, target }) => {
        let notification: Notification
        try {
          notification = new Notification(title, { body: body || undefined, tag })
        } catch (err) {
          // Some browsers (Chrome on Android) only show notifications from a service worker.
          console.warn('Showing a new-mail notification failed', err)
          return
        }
        notification.onclick = () => {
          window.focus()
          notification.close()
          if (target === null) return
          const opener = currentMailOpener()
          if (opener) {
            opener(target)
            return
          }
          const message = target.uid === undefined ? null : { uid: target.uid, uidValidity: target.uidValidity }
          void latest.current.navigate(mailPath(target.accountId, target.folder, message))
        }
        if (latest.current.sound) playChime()
      },
      (err: unknown) => console.warn('Showing a new-mail notification failed', err),
    )
  }, [])

  // The stream, in the holder only.
  useEffect(() => {
    if (!holds) return
    // Counts from before a reconnect are dropped when the new connection's first ones come,
    // not when it opens, so the tab doesn't show 0 in between.
    let fresh = true
    const close = connectNotificationStream({
      onOpen: () => {
        fresh = true
      },
      onCounts: (folders) => {
        const start = fresh
        fresh = false
        setCounts((previous) => {
          const next = new Map(start ? [] : (previous ?? []))
          for (const entry of folders) next.set(countKey(entry.accountId, entry.folder), entry)
          return next
        })
      },
      onArrived: showArrived,
      // Nothing counts any more: the tabs go back to the plain title and icon.
      onStopped: (reason) => {
        if (reason !== 'off') console.warn(`New-mail stream stopped: ${reason}`)
        setCounts(new Map())
      },
    })
    return () => {
      close()
      setCounts(null)
    }
  }, [holds, showArrived])

  const shownBrand = useBrand()
  const inboxUnread = useSyncExternalStore(subscribeInboxUnread, readInboxUnread)
  const shown = active ? total : inboxUnread
  useEffect(() => {
    showTabTotal(shown)
  }, [shown, shownBrand])
  useEffect(() => () => showTabTotal(0), [])
}
