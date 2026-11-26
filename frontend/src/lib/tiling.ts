/**
 * Tiling for the reading pane (specs/021 R9, owner 2026-10-26: "feels like Wayland"):
 * the open message and each compose are tiles in a tree of splits, as in Sway or
 * Hyprland. A new tile splits the last one along its longer side (dwindle); closing one
 * gives its space to its sibling. Dropping a tile on another's edge zone splits that one
 * there; on its middle, the two swap. Each split's share can be dragged.
 */

export interface Rect {
  left: number
  top: number
  width: number
  height: number
}

export type Owner = string | number

export type TileNode<T extends Owner> =
  | { kind: 'leaf'; owner: T }
  | { kind: 'split'; axis: 'x' | 'y'; ratio: number; a: TileNode<T>; b: TileNode<T> }

/** Where a dragged tile lands on another: one of its halves, or its place (swap). */
export type DropZone = 'left' | 'right' | 'top' | 'bottom' | 'center'

/** A split as laid out: its place in the tree, the region it divides and its first side. */
export interface LaidSplit {
  path: ('a' | 'b')[]
  /** "x": side by side; "y": stacked. */
  axis: 'x' | 'y'
  region: Rect
  /** The first side's width ("x") or height ("y"). */
  size: number
  /** The space both sides share, without the gap. */
  available: number
}

/** The smallest a tile gets along a split. */
export const MIN_TILE = 200

/** The most tiles the reading area holds, of any kind: past this each one gets too small
 * to read or write in. */
export const MAX_TILES = 4

export function leaves<T extends Owner>(node: TileNode<T> | null): T[] {
  if (node === null) return []
  return node.kind === 'leaf' ? [node.owner] : [...leaves(node.a), ...leaves(node.b)]
}

/** Whether `node` has room for one more tile. */
export function canAdd<T extends Owner>(node: TileNode<T> | null): boolean {
  return leaves(node).length < MAX_TILES
}

/** `node` without `owner`'s tile: its sibling takes the parent's place. */
export function removeTile<T extends Owner>(node: TileNode<T> | null, owner: T): TileNode<T> | null {
  if (node === null) return null
  if (node.kind === 'leaf') return node.owner === owner ? null : node
  const a = removeTile(node.a, owner)
  const b = removeTile(node.b, owner)
  if (a === null) return b
  if (b === null) return a
  return a === node.a && b === node.b ? node : { ...node, a, b }
}

/** `node` with `owner`'s leaf replaced by `next`. */
function replaceLeaf<T extends Owner>(node: TileNode<T>, owner: T, next: TileNode<T>): TileNode<T> {
  if (node.kind === 'leaf') return node.owner === owner ? next : node
  return { ...node, a: replaceLeaf(node.a, owner, next), b: replaceLeaf(node.b, owner, next) }
}

/** `node` with `from`'s tile handed to `to`, in the same place and size. */
export function renameTile<T extends Owner>(node: TileNode<T> | null, from: T, to: T): TileNode<T> | null {
  return node === null ? null : replaceLeaf(node, from, { kind: 'leaf', owner: to })
}

/** The tiles and splits of `node` filling `area`, `gap` apart. */
export function layout<T extends Owner>(
  node: TileNode<T> | null,
  area: Rect,
  gap: number,
): { tiles: Map<T, Rect>; splits: LaidSplit[] } {
  const tiles = new Map<T, Rect>()
  const splits: LaidSplit[] = []
  const walk = (n: TileNode<T>, rect: Rect, path: ('a' | 'b')[]) => {
    if (n.kind === 'leaf') {
      tiles.set(n.owner, rect)
      return
    }
    const along = n.axis === 'x' ? rect.width : rect.height
    const available = Math.max(along - gap, 0)
    const low = Math.min(MIN_TILE, available / 2)
    const size = Math.round(Math.min(Math.max(available * n.ratio, low), available - low))
    splits.push({ path, axis: n.axis, region: rect, size, available })
    if (n.axis === 'x') {
      walk(n.a, { ...rect, width: size }, [...path, 'a'])
      walk(n.b, { ...rect, left: rect.left + size + gap, width: rect.width - size - gap }, [...path, 'b'])
    } else {
      walk(n.a, { ...rect, height: size }, [...path, 'a'])
      walk(n.b, { ...rect, top: rect.top + size + gap, height: rect.height - size - gap }, [...path, 'b'])
    }
  }
  if (node !== null) walk(node, area, [])
  return { tiles, splits }
}

/** `node` holding exactly `present`: gone tiles removed, new ones (in order) splitting the
 * last tile along its longer side. */
export function reconcile<T extends Owner>(
  node: TileNode<T> | null,
  present: readonly T[],
  area: Rect,
  gap: number,
  /** When this owner is the only tile, the next one goes below it, not beside it (owner,
   * 2026-10-27: the first compose opens under the open message); later tiles dwindle. */
  stackUnder?: T,
) {
  let tree = node
  for (const owner of leaves(tree)) if (!present.includes(owner)) tree = removeTile(tree, owner)
  for (const owner of present) {
    if (leaves(tree).includes(owner)) continue
    const leaf: TileNode<T> = { kind: 'leaf', owner }
    if (tree === null) {
      tree = leaf
      continue
    }
    const all = leaves(tree)
    const last = all[all.length - 1]
    const rect = layout(tree, area, gap).tiles.get(last)
    const below = tree.kind === 'leaf' && stackUnder !== undefined && tree.owner === stackUnder
    const axis = below || (rect && rect.height > rect.width) ? 'y' : 'x'
    tree = replaceLeaf(tree, last, { kind: 'split', axis, ratio: 0.5, a: { kind: 'leaf', owner: last }, b: leaf })
  }
  return tree
}

/** `node` with `dragged` dropped on `target`'s `zone`. */
export function dropTile<T extends Owner>(node: TileNode<T>, dragged: T, target: T, zone: DropZone): TileNode<T> {
  if (dragged === target) return node
  if (zone === 'center') {
    const swap = (n: TileNode<T>): TileNode<T> =>
      n.kind === 'leaf'
        ? n.owner === dragged
          ? { kind: 'leaf', owner: target }
          : n.owner === target
            ? { kind: 'leaf', owner: dragged }
            : n
        : { ...n, a: swap(n.a), b: swap(n.b) }
    return swap(node)
  }
  const rest = removeTile(node, dragged)
  if (rest === null) return node
  const moved: TileNode<T> = { kind: 'leaf', owner: dragged }
  const stay: TileNode<T> = { kind: 'leaf', owner: target }
  const axis = zone === 'left' || zone === 'right' ? 'x' : 'y'
  const first = zone === 'left' || zone === 'top'
  return replaceLeaf(rest, target, { kind: 'split', axis, ratio: 0.5, a: first ? moved : stay, b: first ? stay : moved })
}

/** `node` with the split at `path` given `ratio`. */
export function setRatio<T extends Owner>(node: TileNode<T>, path: readonly ('a' | 'b')[], ratio: number): TileNode<T> {
  if (node.kind === 'leaf') return node
  if (path.length === 0) return { ...node, ratio }
  const [step, ...more] = path
  return step === 'a' ? { ...node, a: setRatio(node.a, more, ratio) } : { ...node, b: setRatio(node.b, more, ratio) }
}

/** Which zone of `rect` the point (x, y) is in: its middle, else the nearest edge's half. */
export function zoneAt(rect: Rect, x: number, y: number): DropZone {
  const px = (x - rect.left) / rect.width
  const py = (y - rect.top) / rect.height
  if (px > 0.3 && px < 0.7 && py > 0.3 && py < 0.7) return 'center'
  const edges: [DropZone, number][] = [
    ['left', px],
    ['right', 1 - px],
    ['top', py],
    ['bottom', 1 - py],
  ]
  return edges.reduce((best, edge) => (edge[1] < best[1] ? edge : best))[0]
}
