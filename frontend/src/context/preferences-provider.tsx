import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode, type RefObject } from 'react'
import { useAppConnection } from '@/context/connection-context'
import { PreferencesContext, type PreferencesValue } from '@/context/preferences-context'
import { useSession } from '@/hooks/use-session'
import { ApiError, getPreferences, patchPreferences } from '@/lib/api'
import {
  applyContrast,
  applyDensity,
  applyMotion,
  applyTextSize,
  applyTheme,
  folderOrderKey,
  followSystemTheme,
  isValidFolderOrder,
  isValidNotifyDetail,
  isValidNotifyFolders,
  isValidNotifyStyle,
  isValidPreference,
  LOCAL_KEY,
  mergedPreferences,
  notifyDetailKey,
  notifyFoldersKey,
  notifyStyleKey,
  parsePreferences,
  preferenceOf,
  readLocalCopy,
  writeLocalCopy,
  type LocalCopy,
  type PreferencesPatch,
  withChange,
} from '@/lib/preferences'

/** `pending` without the entries `sent` still holds unchanged (a field changed again
 * while its PATCH was out stays pending). */
function withoutSent(pending: PreferencesPatch, sent: PreferencesPatch): PreferencesPatch {
  const rest: PreferencesPatch = {}
  for (const [key, value] of Object.entries(pending)) {
    if (!(key in sent) || !Object.is(sent[key], value)) rest[key] = value
  }
  return rest
}

/**
 * Holds the preferences for everyone, signed in or not. Mount inside `SessionProvider`
 * and `ConnectionProvider`, above the routes, so the auth screens read them too.
 *
 * This device's copy (`imapio-preferences`) is the state: a change applies at once and
 * is written to its `pending`. While someone is signed in, `PreferencesSync` (keyed by
 * user) brings in the server's document and saves `pending` in the background. Signed
 * out, the copy is all there is.
 */
export function PreferencesProvider({ children }: { children: ReactNode }) {
  const { session } = useSession()
  const userId = session.status === 'authenticated' ? session.userId : null
  const [copy, setCopy] = useState<LocalCopy>(readLocalCopy)
  // Async callbacks read the copy as it is when they finish, not as it was when they began.
  const copyRef = useRef(copy)

  const commit = useCallback((next: LocalCopy) => {
    copyRef.current = next
    setCopy(next)
    // Blocked storage keeps the change in memory for this page only.
    writeLocalCopy(next)
  }, [])

  // Another tab wrote the copy.
  useEffect(() => {
    function syncFromOtherTab(event: StorageEvent) {
      if (event.key !== LOCAL_KEY) return
      const next = readLocalCopy()
      copyRef.current = next
      setCopy(next)
    }
    window.addEventListener('storage', syncFromOtherTab)
    return () => window.removeEventListener('storage', syncFromOtherTab)
  }, [])

  const change = useCallback(
    (patch: PreferencesPatch) => commit(withChange(copyRef.current, patch, userId)),
    [commit, userId],
  )

  const setPreference = useCallback<PreferencesValue['setPreference']>(
    (field, value) => {
      if (value !== null && !isValidPreference(field, value)) {
        console.warn(`Ignoring an invalid ${field} preference`, value)
        return
      }
      change({ [field]: value })
    },
    [change],
  )

  const resetLayout = useCallback(() => change({ sidebarWidth: null, listWidth: null }), [change])
  const setFolderOrder = useCallback<PreferencesValue['setFolderOrder']>(
    (accountId, names) => {
      if (names !== null && !isValidFolderOrder(names)) {
        console.warn('Ignoring an invalid folder order', names)
        return
      }
      change({ [folderOrderKey(accountId)]: names })
    },
    [change],
  )

  const setNotifyFolders = useCallback<PreferencesValue['setNotifyFolders']>(
    (accountId, names) => {
      if (names !== null && !isValidNotifyFolders(names)) {
        console.warn('Ignoring an invalid notified folder list', names)
        return
      }
      change({ [notifyFoldersKey(accountId)]: names })
    },
    [change],
  )

  const setNotifyChoice = useCallback<PreferencesValue['setNotifyChoice']>(
    (accountId, { style, detail }) => {
      const patch: PreferencesPatch = {}
      if (style !== undefined) {
        if (style !== null && !isValidNotifyStyle(style)) console.warn('Ignoring an invalid notification style', style)
        else patch[notifyStyleKey(accountId)] = style
      }
      if (detail !== undefined) {
        if (detail !== null && !isValidNotifyDetail(detail)) console.warn('Ignoring an invalid notification detail', detail)
        else patch[notifyDetailKey(accountId)] = detail
      }
      if (Object.keys(patch).length > 0) change(patch)
    },
    [change],
  )

  const preferences = useMemo(() => mergedPreferences(copy), [copy])

  const theme = preferenceOf(preferences, 'theme')
  useEffect(() => applyTheme(theme), [theme])
  useEffect(() => (theme === 'system' ? followSystemTheme() : undefined), [theme])
  const density = preferenceOf(preferences, 'density')
  useEffect(() => applyDensity(density), [density])
  const textSize = preferenceOf(preferences, 'textSize')
  useEffect(() => applyTextSize(textSize), [textSize])
  const contrast = preferenceOf(preferences, 'contrast')
  useEffect(() => applyContrast(contrast), [contrast])
  const reduceMotion = preferenceOf(preferences, 'reduceMotion')
  useEffect(() => applyMotion(reduceMotion), [reduceMotion])

  const value = useMemo<PreferencesValue>(
    () => ({ preferences, setPreference, resetLayout, setFolderOrder, setNotifyFolders, setNotifyChoice }),
    [preferences, setPreference, resetLayout, setFolderOrder, setNotifyFolders, setNotifyChoice],
  )

  return (
    <PreferencesContext value={value}>
      {userId !== null && <PreferencesSync key={userId} userId={userId} copy={copy} copyRef={copyRef} commit={commit} />}
      {children}
    </PreferencesContext>
  )
}

/** Waits before retrying a failed load or save: 5 s, 15 s, then every 60 s. */
const RETRY_DELAYS_MS = [5_000, 15_000, 60_000]

function retryDelay(failures: number): number {
  return RETRY_DELAYS_MS[Math.min(failures, RETRY_DELAYS_MS.length) - 1]
}

/**
 * One signed-in user's server sync (research R2). Renders nothing; keyed by user, so
 * signing out or in as someone else unmounts it with its timers.
 *
 * First load: the server's document replaces `prefs`. What happens to `pending` depends
 * on its `owner` when the load began:
 * - this user: every field wins over the server (their latest choice on this device);
 * - `null` (made signed out): a field only fills one the server lacks, else is dropped;
 * - another user: all dropped.
 * A field changed while the load was out stays. Afterwards `owner` is this user. Fields
 * only in the old `prefs` are never sent back: the server may have removed them (Reset
 * layout on another device).
 *
 * Saving: `pending` is PATCHed whenever it is non-empty and this user's, the browser is
 * online and no PATCH is out. Success replaces `prefs` with the reply and drops the
 * sent fields that were not changed since. A 400 drops them (they can never be saved).
 * Any other failure keeps them and retries after 5 s, 15 s, then every 60 s, and at once
 * when an outage (`offline`/`imapioDown`) ends. A failed load retries the same way. No
 * notices either way.
 *
 * Only `offline` pauses the schedule. While `imapioDown` these requests are the probe:
 * on a page where nothing else calls Imapio, nothing else could clear it. They go
 * through `authorizedFetch`, so a reply reports Imapio up like any other request.
 * At most one retry timer exists: a request that starts cancels the one pending.
 */
function PreferencesSync({
  userId,
  copy,
  copyRef,
  commit,
}: {
  userId: string
  copy: LocalCopy
  copyRef: RefObject<LocalCopy>
  commit: (next: LocalCopy) => void
}) {
  const { offline, imapioDown } = useAppConnection()
  const [loaded, setLoaded] = useState(false)
  // Bumped by a retry timer to run the load or save effect again.
  const [retryTick, setRetryTick] = useState(0)
  const failures = useRef(0)
  const retryTimer = useRef<ReturnType<typeof setTimeout> | null>(null)
  const sending = useRef(false)
  const alive = useRef(true)

  const scheduleRetry = useCallback(() => {
    failures.current += 1
    if (retryTimer.current !== null) clearTimeout(retryTimer.current)
    retryTimer.current = setTimeout(() => {
      retryTimer.current = null
      setRetryTick((tick) => tick + 1)
    }, retryDelay(failures.current))
  }, [])

  const cancelRetry = useCallback(() => {
    if (retryTimer.current !== null) clearTimeout(retryTimer.current)
    retryTimer.current = null
  }, [])

  const succeeded = useCallback(() => {
    failures.current = 0
    cancelRetry()
  }, [cancelRetry])

  useEffect(() => {
    alive.current = true
    return () => {
      alive.current = false
      if (retryTimer.current !== null) clearTimeout(retryTimer.current)
      retryTimer.current = null
    }
  }, [])

  useEffect(() => {
    if (loaded || offline) return
    cancelRetry()
    let cancelled = false
    const before = copyRef.current
    getPreferences().then(
      (doc) => {
        if (cancelled) return
        succeeded()
        const server = parsePreferences(doc.preferences)
        const current = copyRef.current
        const pending: PreferencesPatch = {}
        for (const [key, value] of Object.entries(current.pending)) {
          const changedSince =
            current.owner === userId &&
            (before.owner !== userId || !(key in before.pending) || !Object.is(before.pending[key], value))
          const kept =
            changedSince ||
            (before.owner === userId && current.owner === userId) ||
            (before.owner === null && current.owner === null && value !== null && !(key in server))
          if (kept) pending[key] = value
        }
        commit({ prefs: server, pending, owner: userId })
        setLoaded(true)
      },
      (err: unknown) => {
        if (cancelled) return
        console.warn('Loading preferences failed; retrying', err)
        scheduleRetry()
      },
    )
    return () => {
      cancelled = true
    }
  }, [loaded, offline, retryTick, userId, copyRef, commit, cancelRetry, succeeded, scheduleRetry])

  useEffect(() => {
    if (!loaded || offline || sending.current || copy.owner !== userId) return
    const sent = copy.pending
    if (Object.keys(sent).length === 0) return
    cancelRetry()
    sending.current = true
    patchPreferences(sent).then(
      (doc) => {
        sending.current = false
        if (!alive.current) return
        succeeded()
        // Committing re-runs this effect, which sends anything changed meanwhile.
        const current = copyRef.current
        commit({ ...current, prefs: parsePreferences(doc.preferences), pending: withoutSent(current.pending, sent) })
      },
      (err: unknown) => {
        sending.current = false
        if (!alive.current) return
        if (err instanceof ApiError && err.status === 400) {
          console.warn('Preferences rejected; dropping them', sent, err)
          const current = copyRef.current
          commit({ ...current, pending: withoutSent(current.pending, sent) })
          return
        }
        console.warn('Saving preferences failed; retrying', err)
        scheduleRetry()
      },
    )
  }, [copy, loaded, offline, retryTick, userId, copyRef, commit, cancelRetry, succeeded, scheduleRetry])

  // Imapio answered another request: retry now instead of waiting out the delay. (The
  // end of `offline` re-runs the effects above directly.) Declared after them so a
  // request they just started has already taken the pending timer.
  useEffect(() => {
    if (imapioDown || retryTimer.current === null) return
    cancelRetry()
    setRetryTick((tick) => tick + 1)
  }, [imapioDown, cancelRetry])

  return null
}
