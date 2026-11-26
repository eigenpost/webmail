import { useEffect, useLayoutEffect, useRef, useState } from 'react'
import { Notice } from '@/components/ui/notice'
import { useConnection } from '@/context/connection-context'
import { useT } from '@/i18n'

const OFFSET = '--app-top-offset'
const BACK_ONLINE_MS = 3000

function setOffset(px: number) {
  document.documentElement.style.setProperty(OFFSET, `${px}px`)
}

/**
 * A bar across the top, in flow above the app. While shown it publishes its
 * height as `--app-top-offset` on the document root, which the fixed sidebar and every
 * full-height screen (`h-app`, `min-h-app` in index.css) subtract, so it pushes the app
 * down instead of covering it. Hidden, it renders nothing and the offset is 0.
 * When a problem clears it shows "Back online" for 3 s; a new problem replaces it.
 */
export function ConnectionBanner() {
  const t = useT()
  const { banner } = useConnection()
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
          ? t('shell.connectionBanner.offline')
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
