import { useEffect, useRef, useState, type RefObject } from 'react'
import { keyOf, type ListRow } from '@/components/message-list/list-state'

/** J/K held: the highlighted row opens once the key has repeated no more for this long. */
const HOLD_SETTLE_MS = 150

/** J and K: the next or previous message, from anywhere on the mail screen. */
export function useMessageStepping({
  messageOrder,
  orderRef,
  selectedRef,
  pendingStep,
  orderLoading,
  orderIsSearch,
  selectedFolder,
  selectedKey,
  openRowKey,
  onSelectMessage,
}: {
  messageOrder: ListRow[]
  orderRef: RefObject<ListRow[]>
  selectedRef: RefObject<ListRow | null>
  /** J/K pressed while a folder was still loading. */
  pendingStep: RefObject<{ folder: string; direction: 1 | -1 } | null>
  orderLoading: boolean
  orderIsSearch: boolean
  selectedFolder: string
  selectedKey: string | null
  openRowKey: string | null
  onSelectMessage: (row: ListRow, replace?: boolean) => void
}) {
  // J/K held: repeats move a highlight through the rows, and the row it
  // stops on opens once the key has been quiet for `HOLD_SETTLE_MS`, so holding the key
  // loads one message, not one per row. `openHeldRef` is this render's opener for the
  // timer, so it sees the open message and draft as they are when it fires.
  const [highlightKey, setHighlightKey] = useState<string | null>(null)
  const highlightTimer = useRef<number | null>(null)
  const openHeldRef = useRef<((key: string) => void) | null>(null)
  useEffect(() => {
    openHeldRef.current = (key) => {
      setHighlightKey(null)
      const row = orderRef.current.find((candidate) => keyOf(candidate) === key)
      if (row) onSelectMessage(row, selectedRef.current !== null)
    }
  })
  useEffect(
    () => () => {
      if (highlightTimer.current !== null) window.clearTimeout(highlightTimer.current)
    },
    [],
  )

  // J/K pressed before the folder's rows arrived: taken once they do, in that
  // folder. The rows shown are another folder's until the new ones load.
  const orderStale = orderLoading || (!orderIsSearch && messageOrder.some((row) => row.folder !== selectedFolder))
  useEffect(() => {
    const pending = pendingStep.current
    if (pending === null || orderStale || pending.folder !== selectedFolder) return
    pendingStep.current = null
    stepMessage(pending.direction, false)
  })

  /** J (`direction` 1) or K (-1): the next or previous row from the highlight, else the
   * open message; with nothing open J starts at the first row. A single press opens it
   * at once; `held` (the key repeating) only moves the highlight. Pressed while a folder's
   * rows are still loading, it waits for them. */
  function stepMessage(direction: 1 | -1, held: boolean) {
    if (orderStale) {
      if (!held) pendingStep.current = { folder: selectedFolder, direction }
      return
    }
    const fromKey = highlightKey ?? openRowKey
    const index = fromKey === null ? -1 : messageOrder.findIndex((row) => keyOf(row) === fromKey)
    const target = index === -1 ? (direction === 1 ? messageOrder[0] : undefined) : messageOrder[index + direction]
    if (highlightTimer.current !== null) {
      window.clearTimeout(highlightTimer.current)
      highlightTimer.current = null
    }
    if (!held) {
      setHighlightKey(null)
      // At the end of the list a press still opens a pending highlight.
      const row = target ?? (highlightKey === null ? undefined : messageOrder[index])
      if (row && keyOf(row) !== openRowKey) onSelectMessage(row, selectedKey !== null)
      return
    }
    const key = target ? keyOf(target) : highlightKey
    if (key === null) return
    setHighlightKey(key)
    highlightTimer.current = window.setTimeout(() => {
      highlightTimer.current = null
      openHeldRef.current?.(key)
    }, HOLD_SETTLE_MS)
  }

  return { highlightKey, stepMessage }
}
