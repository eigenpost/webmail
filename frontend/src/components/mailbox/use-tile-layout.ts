import { useState } from 'react'
import { useDirection } from '@base-ui/react/direction-provider'
import { BAR_HEIGHT, BAR_WIDTH } from '@/components/compose/compose-window'
import { keyOf, type ListRow } from '@/components/message-list/list-state'
import { useElementSize } from '@/hooks/use-element-size'
import {
  dropTile,
  layout,
  leaves,
  MAX_TILES,
  reconcile,
  removeTile,
  zoneAt,
  type DropZone,
  type Rect,
  type TileNode,
} from '@/lib/tiling'
import { INCOMING_TILE, TILE_GAP, type ComposeSession, type MessageTile, type TileCarry, type TileOwner } from './tiles'

/**
 * Desktop: the open message and each open compose tile the pane (the owner: "feels like
 * Wayland"); minimised composes are bars along its bottom edge, and a maximised one takes the
 * whole pane. This is the tiles' geometry: the person's arrangement, what a carried tile or a
 * dragged row would do to it, and where each tile is on screen.
 */
export function useTileLayout({
  hasOpenMessage,
  selectedMessage,
  messageTiles,
  sessions,
  singlePane,
  composing,
  rowDrag,
  rowTarget,
}: {
  hasOpenMessage: boolean
  selectedMessage: ListRow | null
  messageTiles: MessageTile[]
  sessions: ComposeSession[]
  singlePane: boolean
  composing: boolean
  rowDrag: ListRow | null
  rowTarget: { owner: TileOwner; zone: DropZone } | null
}) {
  const [mainElement, setMainElement] = useState<HTMLElement | null>(null)
  // The person's arrangement of tiles (splits, their shares), reconciled each render with
  // the tiles there are.
  const [tileTree, setTileTree] = useState<TileNode<TileOwner> | null>(null)
  // While a split's handle is being dragged the tiles follow it at once, unanimated.
  const [resizingTiles, setResizingTiles] = useState(false)
  // The tile being carried (a compose by its title bar, a message by its bar's empty
  // space): where it was grabbed, its size, and the pointer, in the pane's coordinates.
  const [carry, setCarry] = useState<{
    id: TileOwner
    dx: number
    dy: number
    x: number
    y: number
    width: number
    height: number
  } | null>(null)
  // Where a carried tile would land; the tiles show that layout while dragging.
  const [dropTarget, setDropTarget] = useState<{ dragged: TileOwner; owner: TileOwner; zone: DropZone } | null>(
    null,
  )
  const mainSize = useElementSize(mainElement)
  // The tiles are laid out from the reading start: a rect's `left` is its distance from
  // the pane's start edge, and the pointer is measured the same way. In right to left that
  // edge is the pane's right one, so a rect is mirrored only when it is put on screen.
  const rtl = useDirection() === 'rtl'
  const onScreen = <R extends Rect | null>(rect: R): R =>
    rect === null || !rtl ? rect : { ...rect, left: mainSize.width - rect.left - rect.width }
  // Every tile counts toward the limit: the open message, the dropped ones and each
  // compose, minimised or not, since a minimised one comes back as a tile.
  const tileCount = (hasOpenMessage ? 1 : 0) + messageTiles.length + sessions.length
  const tilesFull = tileCount >= MAX_TILES
  // A dragged row already open stays where it is; a drop just makes it the one in use.
  const rowOpenAt = rowDrag === null || singlePane ? null : openOwnerOf(rowDrag)
  // What a dragged row would become: a new tile beside the open message, or the open
  // message itself when there is none. Nothing at the limit or for a row already open.
  const rowIncoming: TileOwner | null =
    rowDrag === null || singlePane || tilesFull || rowOpenAt !== null ? null : hasOpenMessage ? INCOMING_TILE : 'message'
  const rowHover = rowIncoming !== null ? rowTarget : null
  const tiling = !singlePane && (composing || messageTiles.length > 0 || rowHover !== null)
  const openComposes = sessions.filter((session) => !session.minimised)
  const maximisedCompose = openComposes.find((session) => session.maximised) ?? null
  const barCount = sessions.length - openComposes.length
  const tileArea: Rect = {
    left: TILE_GAP,
    top: TILE_GAP,
    width: Math.max(mainSize.width - 2 * TILE_GAP, 0),
    height: Math.max(mainSize.height - 2 * TILE_GAP - (barCount > 0 ? BAR_HEIGHT + TILE_GAP : 0), 0),
  }
  // The tiles: the open message (or the empty pane, with nothing else open), each dropped
  // message and each open compose, in the person's arrangement; a maximised compose takes
  // the whole pane.
  const treeTiles: TileOwner[] = [
    ...(hasOpenMessage || (openComposes.length === 0 && messageTiles.length === 0) ? ['message' as const] : []),
    ...messageTiles.map((tile) => tile.id),
    ...openComposes.map((session) => session.id),
  ]
  // Laid out whenever the list is beside the pane, so a row dragged over the open
  // message alone can already find where it would land.
  const tree = singlePane ? null : reconcile(tileTree, treeTiles, tileArea, TILE_GAP, 'message')
  // A carried tile leaves the layout: the others re-tile without it (and are what the
  // pointer is tested against), and over a drop zone they show the drop's layout, with a
  // dashed slot where the carried one would land. It follows the pointer as a ghost. A
  // dragged row is new, so nothing leaves; over a zone the slot shows where it would open.
  const settled = maximisedCompose
    ? { tiles: new Map<TileOwner, Rect>([[maximisedCompose.id, tileArea]]), splits: [] }
    : layout(tree, tileArea, TILE_GAP)
  const carrying = carry !== null && tree !== null && maximisedCompose === null
  const withoutCarried = carrying ? layout(removeTile(tree, carry.id), tileArea, TILE_GAP) : settled
  let previewTree: TileNode<TileOwner> | null = null
  if (tree !== null && maximisedCompose === null) {
    if (carrying && dropTarget !== null) previewTree = dropTile(tree, carry.id, dropTarget.owner, dropTarget.zone)
    else if (rowIncoming !== null && rowHover !== null) previewTree = placeTile(tree, rowIncoming, rowHover)
  }
  const laid = previewTree !== null ? layout(previewTree, tileArea, TILE_GAP) : withoutCarried
  const slotOwner = carrying ? carry.id : rowIncoming
  const carrySlot = previewTree !== null && slotOwner !== null ? (laid.tiles.get(slotOwner) ?? null) : null
  const tileOf = (owner: TileOwner): Rect | null => laid.tiles.get(owner) ?? null
  const ghostRect: Rect | null =
    carry === null
      ? null
      : { left: carry.x - carry.dx, top: carry.y - carry.dy, width: carry.width, height: carry.height }

  /** `base` with `owner` added on `target`'s `zone`. A new tile has nothing to swap
   * with, so the middle splits the target along its longer side. */
  function placeTile(
    base: TileNode<TileOwner>,
    owner: TileOwner,
    target: { owner: TileOwner; zone: DropZone },
  ): TileNode<TileOwner> {
    const withOwner = leaves(base).includes(owner) ? base : appendTile(base, owner)
    const rect = settled.tiles.get(target.owner)
    const zone = target.zone !== 'center' ? target.zone : rect !== undefined && rect.height > rect.width ? 'bottom' : 'right'
    return dropTile(withOwner, owner, target.owner, zone)
  }

  /** `base` with `owner` splitting the last tile, as a new compose does. */
  function appendTile(base: TileNode<TileOwner>, owner: TileOwner): TileNode<TileOwner> {
    return reconcile(base, [...leaves(base), owner], tileArea, TILE_GAP, 'message') ?? base
  }

  /** (`clientX`, `clientY`) in the pane's own coordinates. */
  function inPane(clientX: number, clientY: number): { x: number; y: number } | null {
    if (mainElement === null) return null
    const box = mainElement.getBoundingClientRect()
    return { x: rtl ? box.right - clientX : clientX - box.left, y: clientY - box.top }
  }

  /** The tile under a pointer at (`clientX`, `clientY`) and the zone of it, if any. */
  function dropAt(clientX: number, clientY: number): { owner: TileOwner; zone: DropZone } | null {
    const point = inPane(clientX, clientY)
    if (point === null || maximisedCompose) return null
    const { x, y } = point
    for (const [owner, t] of withoutCarried.tiles) {
      if (x >= t.left && x <= t.left + t.width && y >= t.top && y <= t.top + t.height) {
        return { owner, zone: zoneAt(t, x, y) }
      }
    }
    return null
  }

  /** The nearest tile from `owner`'s in `direction` on screen, by their centres. */
  function tileToward(owner: TileOwner, onScreenDirection: 'left' | 'right' | 'up' | 'down'): TileOwner | null {
    // Tiles are measured from the start edge, which is on the right in right to left.
    const direction =
      rtl && onScreenDirection === 'left' ? 'right' : rtl && onScreenDirection === 'right' ? 'left' : onScreenDirection
    const from = tileOf(owner)
    if (from === null) return null
    const cx = from.left + from.width / 2
    const cy = from.top + from.height / 2
    let best: TileOwner | null = null
    let bestDistance = Infinity
    for (const [other, t] of laid.tiles) {
      const dx = t.left + t.width / 2 - cx
      const dy = t.top + t.height / 2 - cy
      const ahead =
        direction === 'left' ? dx < 0 : direction === 'right' ? dx > 0 : direction === 'up' ? dy < 0 : dy > 0
      const distance = Math.hypot(dx, dy)
      if (other !== owner && ahead && distance < bestDistance) {
        best = other
        bestDistance = distance
      }
    }
    return best
  }

  /** Drops tile `dragged` on `target`'s `zone`: split there, or swap in the middle. */
  function moveTile(dragged: TileOwner, target: TileOwner, zone: DropZone) {
    if (tree === null) return
    setTileTree(dropTile(tree, dragged, target, zone))
  }

  /** Carrying tile `owner` by its bar, the same for a compose and a message: it leaves the
   * layout and follows the pointer, and lands where it is let go. Points are in viewport
   * coordinates. Only the tree moves, so a message tile keeps its message and the address
   * stays as it is. */
  function carryHandlers(owner: TileOwner): TileCarry {
    return {
      onStart(startX, startY) {
        const tile = settled.tiles.get(owner)
        const start = inPane(startX, startY)
        if (tile === undefined || start === null) return
        setCarry({
          id: owner,
          dx: start.x - tile.left,
          dy: start.y - tile.top,
          x: start.x,
          y: start.y,
          width: tile.width,
          height: tile.height,
        })
      },
      onMove(x, y) {
        const point = inPane(x, y)
        if (point !== null) setCarry((prev) => (prev === null ? prev : { ...prev, ...point }))
        const target = dropAt(x, y)
        setDropTarget((prev) => {
          const next = target === null || target.owner === owner ? null : { dragged: owner, ...target }
          if (prev?.owner === next?.owner && prev?.zone === next?.zone) return prev
          return next
        })
      },
      onEnd(x, y) {
        const target = dropAt(x, y)
        setDropTarget(null)
        setCarry(null)
        if (target !== null && target.owner !== owner) moveTile(owner, target.owner, target.zone)
      },
      onCancel() {
        // The tree was never changed while carrying, so clearing the carry puts the tile
        // back where it was.
        setDropTarget(null)
        setCarry(null)
      },
    }
  }
  const messageTile = tiling ? tileOf('message') : null
  // With no compose open on desktop the message fills the pane, square and borderless; the
  // motion runs between that and its tile, so it rounds and gains its border as a compose
  // opens beside it (owner, 2026-10-27: all tiles match).
  const messageFill: Rect | null =
    !singlePane && hasOpenMessage && mainSize.width > 0
      ? { left: 0, top: 0, width: mainSize.width, height: mainSize.height }
      : null
  // The open message's slot is the dashed drop slot while a row would open there.
  const addressIsSlot = rowIncoming === 'message' && carrySlot !== null
  // The open message's tile is being carried by its bar.
  const addressCarried = carry?.id === 'message'

  /** Which tile shows `row` already: the open message's, a dropped one's, or none. */
  function openOwnerOf(row: ListRow): TileOwner | null {
    const key = keyOf(row)
    if (hasOpenMessage && selectedMessage !== null && keyOf(selectedMessage) === key) return 'message'
    return messageTiles.find((tile) => keyOf(tile.row) === key)?.id ?? null
  }

  const barOf = (id: number): Rect | null => {
    const at = sessions.filter((session) => session.minimised).findIndex((session) => session.id === id)
    if (at === -1) return null
    return {
      left: TILE_GAP + at * (BAR_WIDTH + TILE_GAP),
      top: mainSize.height - TILE_GAP - BAR_HEIGHT,
      width: BAR_WIDTH,
      height: BAR_HEIGHT,
    }
  }

  return {
    addressCarried,
    addressIsSlot,
    appendTile,
    barOf,
    carry,
    carryHandlers,
    carrySlot,
    dropAt,
    ghostRect,
    laid,
    mainSize,
    maximisedCompose,
    messageFill,
    messageTile,
    moveTile,
    onScreen,
    openOwnerOf,
    placeTile,
    resizingTiles,
    rowHover,
    rowIncoming,
    rtl,
    setMainElement,
    setResizingTiles,
    setTileTree,
    tileOf,
    tileToward,
    tilesFull,
    tiling,
    tree,
  }
}
