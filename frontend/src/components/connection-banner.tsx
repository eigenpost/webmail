import { useEffect, useLayoutEffect, useRef, useState } from 'react'
import { Notice } from '@eigenpost/ui/components/notice'
import { useConnection } from '@/context/connection-context'
import { useClock } from '@/hooks/use-clock'
import { useT, type Translate } from '@/i18n'
import { formatCompactTimestamp, type Clock } from '@eigenpost/i18n/format-date'
import { readOfflineSession } from '@/lib/offline-session'

const OFFSET = '--app-top-offset'
const BACK_ONLINE_MS = 3000

function setOffset(px: number) {
  document.documentElement.style.setProperty(OFFSET, `${px}px`)
}

/** Offline, with when Eigenpost last answered when this device kept that, since mail shown
 * from the cache is only as fresh as that answer. */
function offlineText(t: Translate, clock: Clock | undefined): string {
  const lastAnswerAt = readOfflineSession()?.lastAnswerAt
  if (lastAnswerAt === undefined) return t('shell.connectionBanner.offline')
  return t('shell.connectionBanner.offlineUpdated', { time: formatCompactTimestamp(lastAnswerAt, clock) })
}

/**
 * A bar across the top, in flow above the app. While shown it publishes its
 * height as `--app-top-offset` on the document root, which the fixed sidebar and every
 * full-height screen (`h-app`, `min-h-app` in the shared theme, `@eigenpost/ui` styles.css) subtract, so it pushes the app
 * down instead of covering it. Hidden, it renders nothing and the offset is 0.
 * When a problem clears it shows "Back online" for 3 s; a new problem replaces it.
 */
export function ConnectionBanner() {
  const t = useT()
  const { banner } = useConnection()
  const clock = useClock()
  const ref = useRef<HTMLDivElement>(null)
  const [previous, setPrevious] = useState(banner)
  const [recovered, setRecovered] = useState(false)

  if (banner !== previous) {
    setPrevious(banner)
    setRecovered(previous !== null && banner === null)
  }

  useEffect(() => {
    if (!recovered) return
    const timer = setTimeout(() => setRecovered(false), BACK_ONLINE_MS)
    return () => clearTimeout(timer)
  }, [recovered])

  // The banner's value names the state; the words shown are looked up from it.
  const state = banner ?? (recovered ? 'Back online' : null)
  const text =
    state === null
      ? null
      : state === 'Back online'
        ? t('shell.connectionBanner.backOnline')
        : state === "You're offline"
          ? offlineText(t, clock)
          : t('shell.connectionBanner.serverDown')

  useLayoutEffect(() => {
    const element = ref.current
    if (text === null || element === null) {
      setOffset(0)
      return
    }
    setOffset(element.getBoundingClientRect().height)
    if (typeof ResizeObserver === 'undefined') return () => setOffset(0)
    const observer = new ResizeObserver(() => setOffset(element.getBoundingClientRect().height))
    observer.observe(element)
    return () => {
      observer.disconnect()
      setOffset(0)
    }
  }, [text])

  if (text === null) return null
  return (
    <Notice
      ref={ref}
      tone={state === 'Back online' ? 'success' : state === "You're offline" ? 'warning' : 'danger'}
      role="status"
      aria-live="polite"
      className="justify-center rounded-none border-b px-4 py-1.5 text-center font-medium"
    >
      {text}
    </Notice>
  )
}
