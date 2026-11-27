import { useEffect, useEffectEvent, useRef, useState, type RefObject } from 'react'

export type Pane = 'list' | 'message' | 'compose'

/** The side coming in is visible from the start, so focus can land in it at once; the side
 * going out keeps being drawn until its slide ends. */
const SHOWING = 'transition-[translate,opacity] ease-motion'
const HIDING = 'transition-[translate,opacity,visibility] ease-motion'

/** The list and the open message are one cell on a phone: the message slides in over the list from
 * the inline end (the list shifts back a little and dims), and slides out again on Back. Only a
 * change between the two slides; a message opened from a link was never over a list and simply
 * shows, and compose has its own rise. `inert` moves the interaction over at once. With less
 * motion only the fade is left (`motion-fade`).
 *
 * Opening a message moves focus to its subject and says it in a polite live region, and Back puts
 * focus on the row it was opened from. */
export function usePhonePane({
  phone,
  pane,
  openRowKey,
  mainRef,
  listRef,
  focusList,
}: {
  phone: boolean
  pane: Pane
  openRowKey: string | null
  mainRef: RefObject<HTMLElement | null>
  listRef: RefObject<HTMLElement | null>
  /** The list's own fallback: the open row, else the last focused, else the first. */
  focusList: () => void
}) {
  // The pane before this one, kept as the pane changes.
  const [change, setChange] = useState<{ from: Pane; to: Pane }>({ from: pane, to: pane })
  if (change.to !== pane) setChange({ from: change.to, to: pane })
  const swap = (change.from === 'list' && change.to === 'message') || (change.from === 'message' && change.to === 'list')
  const sliding = phone && swap

  const [announcement, setAnnouncement] = useState('')

  // The row of the message on screen, for Back.
  const openedRow = useRef<string | null>(null)
  useEffect(() => {
    if (pane === 'message' && openRowKey !== null) openedRow.current = openRowKey
  }, [pane, openRowKey])

  /** Moves focus for the pane just shown; false while that pane can't take it yet. */
  const moveFocus = useEffectEvent((to: Pane): boolean => {
    if (!phone || !swap) return true
    if (to === 'message') {
      const heading = mainRef.current?.querySelector<HTMLElement>('h1')
      if (!heading) return true
      heading.tabIndex = -1
      heading.focus({ preventScroll: true })
      setAnnouncement(heading.textContent ?? '')
      return document.activeElement === heading
    }
    setAnnouncement('')
    const key = openedRow.current
    const row =
      key === null
        ? null
        : listRef.current?.querySelector<HTMLElement>(`[data-row-key="${CSS.escape(key)}"] [data-row-open]`)
    if (!row) {
      focusList()
      return true
    }
    row.focus()
    return document.activeElement === row
  })
  // Once per change of pane. With less motion every element transitions for a moment, and the
  // side just shown stays hidden, unable to take focus, for a frame or two: tried again until it
  // takes, for a few frames at most.
  useEffect(() => {
    let frame = 0
    let tries = 0
    const attempt = () => {
      tries += 1
      if (!moveFocus(change.to) && tries < 5) frame = requestAnimationFrame(attempt)
    }
    attempt()
    return () => cancelAnimationFrame(frame)
  }, [change])

  const listShown = pane === 'list'
  const mainShown = pane !== 'list'
  const listClass = phone
    ? [
        'motion-fade',
        sliding && (listShown ? SHOWING : HIDING),
        sliding && (listShown ? 'duration-(--motion-base)' : 'duration-(--motion-slow)'),
        !listShown && '-translate-x-6 rtl:translate-x-6 opacity-60',
      ]
    : []
  // The message leaves the page the moment Back is taken, so what the pane would draw while it
  // slides out is the wide layout's "No message selected". Its content is hidden instead and the
  // pane goes as a plain sheet, uncovering the list.
  const mainClass = phone
    ? [
        'motion-fade bg-background',
        sliding && (mainShown ? SHOWING : HIDING),
        sliding && (mainShown ? 'duration-(--motion-slow)' : 'duration-(--motion-base)'),
        !mainShown && 'pointer-events-none translate-x-1/4 rtl:-translate-x-1/4 opacity-0 *:invisible',
      ]
    : []

  return {
    /** Where the compose on screen came from: the list's floating Compose, or the message. */
    composeFrom: change.from === 'list' ? ('button' as const) : ('bottom' as const),
    announcement,
    listClass,
    mainClass,
  }
}
