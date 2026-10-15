import { useEffect, useLayoutEffect, useRef, useState } from 'react'
import { Notice } from '@/components/ui/notice'
import { useConnection } from '@/context/connection-context'

const OFFSET = '--app-top-offset'
const BACK_ONLINE_MS = 3000

function setOffset(px: number) {
  document.documentElement.style.setProperty(OFFSET, `${px}px`)
}

/**
 * A bar across the top, in flow above the app (FR-006). While shown it publishes its
 * height as `--app-top-offset` on the document root, which the fixed sidebar and every
 * full-height screen (`h-app`, `min-h-app` in index.css) subtract, so it pushes the app
 * down instead of covering it. Hidden, it renders nothing and the offset is 0.
 * When a problem clears it shows "Back online" for 3 s; a new problem replaces it.
 */
export function ConnectionBanner() {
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

  const text = banner ?? (recovered ? 'Back online' : null)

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
      tone={text === 'Back online' ? 'success' : text === "You're offline" ? 'warning' : 'danger'}
      role="status"
      aria-live="polite"
      className="justify-center rounded-none border-b px-4 py-1.5 text-center font-medium"
    >
      {text}
    </Notice>
  )
}
