import type { ComposeInitialValues } from '@/components/compose-view'
import type { ListRow } from '@/components/message-list/list-state'

/** At most this many compose windows on desktop. */
export const MAX_COMPOSE = 3

/** A tile in the reading pane: the open message, a dropped message ("m:" and a number),
 * or a compose by its id. */
export type TileOwner = 'message' | number | `m:${string}`

/** Where a row being dragged would open, while it is over the reading area. */
export const INCOMING_TILE: TileOwner = 'm:incoming'

/** A message dropped beside the open one. */
export interface MessageTile {
  id: `m:${string}`
  /** Its view's React key, traded with the open message's when it is focused. */
  slot: string
  /** The message, its folder and the folder's UIDVALIDITY when it was opened. */
  row: ListRow
  /** Moved or deleted (here or elsewhere): the tile says so until closed. */
  gone: boolean
}

/** What a tile's bar does with a drag: viewport points, as `carryHandlers` takes them. */
export interface TileCarry {
  onStart: (x: number, y: number) => void
  onMove: (x: number, y: number) => void
  onEnd: (x: number, y: number) => void
  /** Esc, the window losing focus or the pointer taken away: the tile goes back. */
  onCancel: () => void
}

/** The gap between tiles in the reading pane. */
export const TILE_GAP = 8

/** One open compose: its starting values and, on desktop, its window. */
export interface ComposeSession {
  id: number
  initialValues?: ComposeInitialValues
  minimised: boolean
  maximised: boolean
  /** Stacking order; the highest is in front. */
  z: number
}

/** What a compose reports for its window title and minimised bar. */
export interface ComposeSummary {
  title: string
  status?: string
}
