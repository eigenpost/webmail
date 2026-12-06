/**
 * Moves a tile into its new place smoothly when the layout changes (owner, 2026-10-26:
 * "can we animate it a bit?"). Only transform and clip-path animate, never a layout
 * property, so motion never costs a layout. The tile takes its new place and size at once, laid out at
 * that size, so its content is never stretched or squished; a translate carries it from
 * where it was, and a tile that grew opens from its old size with a clip (FLIP without
 * scale). Less-motion settings stop it with every other transition (the shared theme).
 */
import { useLayoutEffect, useRef, type RefObject } from 'react'
import type { Rect } from '@/lib/tiling'

const DURATION = 320

/**
 * `rounded` says whether the element is a tile at `rect` (its own border radius, read
 * from its style, so the clip never cuts into its border) or the open message filling the
 * pane (square), so the message rounds its corners as it becomes a tile and squares them
 * again as it fills the pane.
 */
export function useTileMotion(ref: RefObject<HTMLElement | null>, rect: Rect | null, animate: boolean, rounded = true) {
  const previous = useRef<{ rect: Rect; radius: number } | null>(null)
  const left = rect?.left
  const top = rect?.top
  const width = rect?.width
  const height = rect?.height
  useLayoutEffect(() => {
    const from = previous.current
    const element = ref.current
    const radius = rounded && element !== null ? Number.parseFloat(getComputedStyle(element).borderTopLeftRadius) || 0 : 0
    previous.current =
      left === undefined || top === undefined || width === undefined || height === undefined
        ? null
        : { rect: { left, top, width, height }, radius }
    const to = previous.current
    if (!animate || element === null || from === null || to === null || to.rect.width === 0 || to.rect.height === 0) return
    // Filling the pane before and after: the window resized, nothing to animate.
    if (!rounded && from.radius === 0) return
    const a = from.rect
    const b = to.rect
    if (a.left === b.left && a.top === b.top && a.width === b.width && a.height === b.height && from.radius === to.radius) {
      return
    }
    element.style.transition = 'none'
    element.style.transform = `translate(${a.left - b.left}px, ${a.top - b.top}px)`
    element.style.clipPath = `inset(0 ${Math.max(b.width - a.width, 0)}px ${Math.max(b.height - a.height, 0)}px 0 round ${from.radius}px)`
    // Not cancelled on cleanup: a re-run with nothing new to animate (React's development
    // double run) would otherwise leave the tile stuck mid-transform.
    requestAnimationFrame(() => {
      const easing = `${DURATION}ms cubic-bezier(0.2, 0.8, 0.2, 1)`
      element.style.transition = `transform ${easing}, clip-path ${easing}, border-color ${easing}`
      element.style.transform = ''
      element.style.clipPath = `inset(0 0 0 0 round ${to.radius}px)`
    })
  }, [ref, left, top, width, height, animate, rounded])
}
