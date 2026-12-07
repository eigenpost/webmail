/**
 * New-mail notifications and the tab total, for the signed-in person.
 *
 * One tab per browser does the work: the one holding the Web Lock `eigenpost-notifier`, taken
 * while notifications are on and the browser allows them. It alone opens the person's
 * new-mail stream, shows the system notifications and plays the sound, so one arrival is one
 * notification however many tabs are open. When it closes, the browser hands the lock to
 * another tab, which opens the stream in turn.
 *
 * Every tab shows the total in its title and icon. The holder shares it with the other tabs
 * over the BroadcastChannel `eigenpost-notifier`, and a tab that opens asks for the latest. The
 * tabs also tell each other when they have focus: Eigenpost focused in any tab means the person
 * is looking, and no system notification shows.
 *
 * Two switches decide what an arrival shows: a system notification, an in-app banner (the
 * bottom message, with Open); both, or neither and only the count. Exactly one tab shows a banner: the
 * holder if it has focus, else the focused tab, which the holder sends it to. With no tab
 * focused the holder keeps it and hands it to whichever tab the person comes back to, so it is
 * there on return and hides like any other message from then on.
 */
import { useCallback, useEffect, useMemo, useRef, useState, useSyncExternalStore } from 'react'
import { useNavigate } from 'react-router'
import { useNotify } from '@eigenpost/ui/lib/notify'
import { t } from '@/i18n'
import { usePreferences } from '@/context/preferences-context'
import { useAccounts } from '@/hooks/use-accounts'
import { useSession } from '@/hooks/use-session'
import type { AccountListItem } from '@eigenpost/api/types'
import { useBrand } from '@eigenpost/session/brand'
import { playChime } from '@/lib/chime'
import { folderDisplayName, folderRole } from '@/lib/folder-role'
import { readFolders } from '@/lib/mail-cache/store'
import { currentMailOpener, type MailTarget } from '@/lib/mail-opener'
import { mailPath } from '@/lib/mail-route'
import { usePushDevice } from '@/lib/push'
import { decodeEncodedWords } from '@/lib/mime'
import { rememberAccount } from '@/lib/tab-account'
import { notificationPermission, takeLegacySetting } from '@/lib/notification-permission'
import {
  connectNotificationStream,
  type Arrived,
  type ArrivedMessage,
  type FolderCount,
} from '@/lib/notification-stream'
import {
  notifyFoldersOf,
  preferenceOf,
  type NotifyDetail,
} from '@/lib/preferences'
import { readInboxUnread, setInboxUnread, showTabTotal, subscribeInboxUnread } from '@/lib/tab-badge'

const LOCK_NAME = 'eigenpost-notifier'
const CHANNEL_NAME = 'eigenpost-notifier'

/** An in-app banner, as sent between tabs. */
interface Banner {
  text: string
  count: number
  target: MailTarget | null
}

type ChannelMessage =
  | { type: 'total'; userId: string; total: number }
  | { type: 'banner'; userId: string; tab: string; banners: Banner[] }
  | { type: 'ask'; userId: string; tab: string }
  | { type: 'focus'; userId: string; tab: string; focused: boolean }

function parseChannelMessage(data: unknown): ChannelMessage | null {
  if (typeof data !== 'object' || data === null) return null
  const message = data as Record<string, unknown>
  if (typeof message.userId !== 'string') return null
  if (message.type === 'total' && typeof message.total === 'number') {
    return { type: 'total', userId: message.userId, total: message.total }
  }
  if (message.type === 'banner' && typeof message.tab === 'string' && Array.isArray(message.banners)) {
    const banners = message.banners.filter(isBanner)
    return { type: 'banner', userId: message.userId, tab: message.tab, banners }
  }
  if (message.type === 'ask' && typeof message.tab === 'string') {
    return { type: 'ask', userId: message.userId, tab: message.tab }
  }
  if (message.type === 'focus' && typeof message.tab === 'string' && typeof message.focused === 'boolean') {
    return { type: 'focus', userId: message.userId, tab: message.tab, focused: message.focused }
  }
  return null
}

function isTarget(value: unknown): value is MailTarget {
  if (typeof value !== 'object' || value === null) return false
  const target = value as Record<string, unknown>
  return (
    typeof target.accountId === 'string' &&
    typeof target.folder === 'string' &&
    (target.uid === undefined || typeof target.uid === 'number') &&
    (target.uidValidity === undefined || typeof target.uidValidity === 'number')
  )
}

function isBanner(value: unknown): value is Banner {
  if (typeof value !== 'object' || value === null) return false
  const banner = value as Record<string, unknown>
  return (
    typeof banner.text === 'string' &&
    typeof banner.count === 'number' &&
    (banner.target === null || isTarget(banner.target))
  )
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
  count: number
  target: MailTarget | null
}

async function notificationFor(
  { messages, count }: Arrived,
  detail: NotifyDetail,
  accounts: AccountListItem[] | null,
): Promise<Shown> {
  const first: ArrivedMessage | undefined = messages[0]
  const where = await whereLine(accounts, messages)
  if (count === 1 && first) {
    const sender = first.from.name ? decodeEncodedWords(first.from.name) : first.from.email
    const subject = detail === 'full' ? decodeEncodedWords(first.subject) : ''
    return {
      title: detail === 'none' ? t('notices.newMail') : sender || t('notices.newMail'),
      body: [subject, where].filter(Boolean).join('\n'),
      tag: `eigenpost-new-mail-${first.accountId}-${first.folder}-${first.uid}`,
      count,
      target: { accountId: first.accountId, folder: first.folder, uid: first.uid, uidValidity: first.uidValidity },
    }
  }
  return {
    title: t('notices.newMessages', { count }),
    body: where,
    tag: first ? `eigenpost-new-mail-burst-${first.accountId}-${first.folder}-${first.uid}` : 'eigenpost-new-mail-burst',
    count,
    target: first ? { accountId: first.accountId, folder: first.folder } : null,
  }
}

function bannerFor(shown: Shown): Banner {
  const text = [shown.title, ...shown.body.split('\n')].filter(Boolean).join(' · ')
  return { text, count: shown.count, target: shown.target }
}

/** Several banners waiting for the same tab become one: the bottom message shows one at a time. */
function mergeBanners(banners: Banner[]): Banner | null {
  if (banners.length <= 1) return banners[0] ?? null
  const count = banners.reduce((sum, banner) => sum + banner.count, 0)
  const first = banners[0].target
  return { text: t('notices.newMessages', { count }), count, target: first ? { accountId: first.accountId, folder: first.folder } : null }
}

export function useNotifier(userId: string): void {
  const navigate = useNavigate()
  const { setActiveAccountId } = useSession()
  const { preferences, setPreference } = usePreferences()
  const enabled = preferenceOf(preferences, 'notifications')
  const sound = preferenceOf(preferences, 'notifySound')
  // The browser's permission only gates system notifications: banners and the count need none.
  const active = enabled
  const notify = useNotify()
  // With push on, the device's notifications come from the server; showing them here as well would
  // double each one.
  const pushOn = usePushDevice().state === 'on'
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
  // Banners that came while no tab had focus, for the tab the person comes back to.
  const pendingBanners = useRef<Banner[]>([])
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
  const latest = useRef({
    holds,
    holderTotal,
    accounts,
    sound,
    navigate,
    setActiveAccountId,
    refetchAccounts,
    preferences,
    notify,
    pushOn,
  })
  useEffect(() => {
    latest.current = {
      holds,
      holderTotal,
      accounts,
      sound,
      navigate,
      setActiveAccountId,
      refetchAccounts,
      preferences,
      notify,
      pushOn,
    }
  })

  /** Opens what a notification or banner points at, by the mail screen's rules when it's open. */
  const openTarget = useCallback((target: MailTarget) => {
    const opener = currentMailOpener()
    if (opener) {
      opener(target)
      return
    }
    // The address no longer names the account, so the tab switches to the mail's account first;
    // otherwise the folder and message would be looked up in whichever account the tab was showing.
    // Saving it for the tab as well keeps a reload on the same account.
    latest.current.setActiveAccountId(target.accountId)
    rememberAccount(target.accountId)
    void latest.current.navigate(mailPath(target.folder, target.uid ?? null))
  }, [])

  /** Shows banners in this tab, as the bottom message with Open. */
  const showBanners = useCallback(
    (banners: Banner[]) => {
      const banner = mergeBanners(banners)
      if (banner === null) return
      const { target } = banner
      latest.current.notify({
        tone: 'neutral',
        text: banner.text,
        action: target ? { label: t('notices.open'), onAction: () => openTarget(target) } : undefined,
      })
    },
    [openTarget],
  )

  /** Hands banners to the one tab the person is looking at, or keeps them until they look. */
  const routeBanners = useCallback(
    (banners: Banner[]) => {
      if (document.hasFocus()) {
        showBanners(banners)
        return
      }
      const [looking] = focusedElsewhere.current
      if (looking !== undefined) {
        post({ type: 'banner', userId, tab: looking, banners })
        return
      }
      pendingBanners.current.push(...banners)
    },
    [showBanners, post, userId],
  )

  /** The person came back to `to` (this tab or another): it gets the waiting banners. */
  const deliverPending = useCallback(
    (to: string) => {
      const banners = pendingBanners.current
      if (banners.length === 0) return
      pendingBanners.current = []
      if (to === tab) showBanners(banners)
      else post({ type: 'banner', userId, tab: to, banners })
    },
    [showBanners, post, tab, userId],
  )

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
      } else if (message.type === 'banner') {
        if (message.tab === tab) showBanners(message.banners)
      } else if (message.type === 'ask') {
        focused(document.hasFocus())
        const { holds: holding, holderTotal: shared } = latest.current
        if (holding && shared !== null) post({ type: 'total', userId, total: shared })
      } else if (message.focused) {
        focusedElsewhere.current.add(message.tab)
        if (latest.current.holds) deliverPending(message.tab)
      } else {
        focusedElsewhere.current.delete(message.tab)
      }
    }
    post({ type: 'ask', userId, tab })
    focused(document.hasFocus())
    const onFocus = () => {
      focused(true)
      if (latest.current.holds) deliverPending(tab)
    }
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
  }, [userId, tab, post, showBanners, deliverPending])

  // A new holder learns which tabs have focus, and shares the total.
  useEffect(() => {
    if (holds) post({ type: 'ask', userId, tab })
  }, [holds, post, userId, tab])

  useEffect(() => {
    if (holds && holderTotal !== null) post({ type: 'total', userId, total: holderTotal })
  }, [holds, holderTotal, post, userId])

  /** A system notification; false when the browser wouldn't show it. */
  const showSystem = useCallback(
    async ({ title, body, tag, target }: Shown): Promise<boolean> => {
      // Through the worker when there is one: some browsers (Chrome on Android) show nothing else. Its
      // click then goes through the worker, which hands `open` back to the app.
      const registration =
        'serviceWorker' in navigator
          ? await navigator.serviceWorker.getRegistration().catch((err: unknown) => {
              console.warn('Finding the service worker failed', err)
              return undefined
            })
          : undefined
      if (registration) {
        try {
          await registration.showNotification(title, { body: body || undefined, tag, data: { open: target } })
          return true
        } catch (err) {
          console.warn('Showing a new-mail notification failed', err)
          return false
        }
      }
      let notification: Notification
      try {
        notification = new Notification(title, { body: body || undefined, tag })
      } catch (err) {
        console.warn('Showing a new-mail notification failed', err)
        return false
      }
      notification.onclick = () => {
        window.focus()
        notification.close()
        if (target !== null) openTarget(target)
      }
      return true
    },
    [openTarget],
  )

  const showArrived = useCallback(
    (arrived: Arrived) => {
      const { accounts: known, refetchAccounts: refetch, preferences: prefs, pushOn: pushed } = latest.current
      const wantSystem = preferenceOf(prefs, 'notifySystem')
      const wantBanner = preferenceOf(prefs, 'notifyBanner')
      // Neither: only the tab's count, which the counts already keep.
      if (!wantSystem && !wantBanner) return
      const detail = preferenceOf(prefs, 'notifyDetail')
      if (arrived.messages.some((m) => !known?.some((a) => a.id === m.accountId))) refetch()
      // Judged now, as the mail arrives; a banner goes wherever the person is once it's ready.
      const looking = document.hasFocus() || focusedElsewhere.current.size > 0
      const system = !looking && !pushed && notificationPermission() === 'granted'
      notificationFor(arrived, detail, known)
        .then(async (shown) => {
          let shownAny = false
          if (wantBanner) {
            routeBanners([bannerFor(shown)])
            shownAny = true
          }
          if (wantSystem && system && (await showSystem(shown))) shownAny = true
          if (shownAny && latest.current.sound) playChime()
        })
        .catch((err: unknown) => console.warn('Showing new mail failed', err))
    },
    [routeBanners, showSystem],
  )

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
  useEffect(
    () => () => {
      setInboxUnread(0)
      showTabTotal(0)
    },
    [],
  )
}
