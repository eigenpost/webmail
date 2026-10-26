import { useEffect, useState } from 'react'

/** `element`'s content-box size, kept current with a ResizeObserver (measured once where
 * there is none). */
export function useElementSize(element: HTMLElement | null): { width: number; height: number } {
  const [size, setSize] = useState({ width: 0, height: 0 })
  useEffect(() => {
    if (element === null) return
    if (typeof ResizeObserver === 'undefined') {
      // Environments without it (jsdom) get one measurement.
      const { width, height } = element.getBoundingClientRect()
      setSize({ width, height })
      return
    }
    const observer = new ResizeObserver(([entry]) => {
      const { width, height } = entry.contentRect
      setSize((prev) => (prev.width === width && prev.height === height ? prev : { width, height }))
    })
    observer.observe(element)
    return () => observer.disconnect()
  }, [element])
  return size
}
