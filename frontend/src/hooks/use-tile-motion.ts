/**
 * Moves a tile into its new place smoothly when the layout changes (owner, 2026-10-26:
 * "can we animate it a bit?"). Only transform and clip-path animate, never a layout
 * property (019's motion rule). The tile takes its new place and size at once, laid out at
 * that size, so its content is never stretched or squished; a translate carries it from
 * where it was, and a tile that grew opens from its old size with a clip (FLIP without
 * scale). Less-motion settings stop it with every other transition (`index.css`).
 */
import { useLayoutEffect, useRef, type RefObject } from 'react'
import type { Rect } from '@/lib/tiling'

const DURATION = 320

export function useTileMotion(ref: RefObject<HTMLElement | null>, rect: Rect | null, animate: boolean) {
  const previous = useRef<Rect | null>(null)
  const left = rect?.left
  const top = rect?.top
  const width = rect?.width
  const height = rect?.height
  useLayoutEffect(() => {
    const from = previous.current
    const element = ref.current
    previous.current =
      left === undefined || top === undefined || width === undefined || height === undefined
        ? null
        : { left, top, width, height }
    const to = previous.current
    if (!animate || element === null || from === null || to === null || to.width === 0 || to.height === 0) return
    if (from.left === to.left && from.top === to.top && from.width === to.width && from.height === to.height) return
    element.style.transition = 'none'
    element.style.transform = `translate(${from.left - to.left}px, ${from.top - to.top}px)`
    element.style.clipPath = `inset(0 ${Math.max(to.width - from.width, 0)}px ${Math.max(to.height - from.height, 0)}px 0 round 8px)`
    // Not cancelled on cleanup: a re-run with nothing new to animate (React's development
    // double run) would otherwise leave the tile stuck mid-transform.
    requestAnimationFrame(() => {
      const easing = `${DURATION}ms cubic-bezier(0.2, 0.8, 0.2, 1)`
      element.style.transition = `transform ${easing}, clip-path ${easing}`
      element.style.transform = ''
      element.style.clipPath = 'inset(0 0 0 0 round 8px)'
    })
  }, [ref, left, top, width, height, animate])
}
