import { describe, expect, it } from 'vitest'
import {
  canAdd,
  dropTile,
  layout,
  leaves,
  MAX_TILES,
  MIN_TILE,
  reconcile,
  removeTile,
  renameTile,
  setRatio,
  zoneAt,
  type Rect,
  type TileNode,
} from '@/lib/tiling'

const AREA: Rect = { left: 0, top: 0, width: 1008, height: 600 }
const GAP = 8

const leaf = (owner: string): TileNode<string> => ({ kind: 'leaf', owner })
const split = (
  axis: 'x' | 'y',
  a: TileNode<string>,
  b: TileNode<string>,
  ratio = 0.5,
): TileNode<string> => ({ kind: 'split', axis, ratio, a, b })

describe('reconcile (dwindle)', () => {
  it('starts with one tile filling the area', () => {
    const tree = reconcile<string>(null, ['message'], AREA, GAP)
    expect(tree).toEqual(leaf('message'))
    expect(layout(tree, AREA, GAP).tiles.get('message')).toEqual(AREA)
  })

  it('splits the last tile along its longer side, half and half', () => {
    const tree = reconcile<string>(null, ['message', 'c1'], AREA, GAP)
    expect(tree).toEqual(split('x', leaf('message'), leaf('c1')))
    const { tiles } = layout(tree, AREA, GAP)
    expect(tiles.get('message')).toEqual({ left: 0, top: 0, width: 500, height: 600 })
    expect(tiles.get('c1')).toEqual({ left: 508, top: 0, width: 500, height: 600 })
  })

  it('with stackUnder, the first compose goes below the open message; later ones dwindle', () => {
    const first = reconcile<string>(null, ['message', 'c1'], AREA, GAP, 'message')
    expect(first).toEqual(split('y', leaf('message'), leaf('c1')))
    const second = reconcile<string>(first, ['message', 'c1', 'c2'], AREA, GAP, 'message')
    expect(second).toEqual(split('y', leaf('message'), split('x', leaf('c1'), leaf('c2'))))
    // Two composes and no message: stackUnder doesn't apply.
    expect(reconcile<string>(null, ['c1', 'c2'], AREA, GAP, 'message')).toEqual(split('x', leaf('c1'), leaf('c2')))
  })

  it('the third tile halves the second along its longer side (now stacked)', () => {
    const tree = reconcile<string>(null, ['message', 'c1', 'c2'], AREA, GAP)
    expect(tree).toEqual(split('x', leaf('message'), split('y', leaf('c1'), leaf('c2'))))
    const { tiles } = layout(tree, AREA, GAP)
    expect(tiles.get('c1')).toEqual({ left: 508, top: 0, width: 500, height: 296 })
    expect(tiles.get('c2')).toEqual({ left: 508, top: 304, width: 500, height: 296 })
  })

  it('drops tiles no longer present and keeps the rest of the arrangement', () => {
    const start = reconcile<string>(null, ['message', 'c1', 'c2'], AREA, GAP)
    expect(reconcile(start, ['message', 'c2'], AREA, GAP)).toEqual(split('x', leaf('message'), leaf('c2')))
    expect(reconcile(start, [], AREA, GAP)).toBeNull()
  })

  it('returns the same tree when nothing changed', () => {
    const start = reconcile<string>(null, ['message', 'c1'], AREA, GAP)
    expect(reconcile(start, ['message', 'c1'], AREA, GAP)).toBe(start)
  })
})

describe('layout', () => {
  it('keeps each side at least MIN_TILE along a split', () => {
    const tree = split('x', leaf('a'), leaf('b'), 0.05)
    const { tiles, splits } = layout(tree, AREA, GAP)
    expect(tiles.get('a')?.width).toBe(MIN_TILE)
    expect(splits).toEqual([{ path: [], axis: 'x', region: AREA, size: MIN_TILE, available: 1000 }])
    expect(layout(split('x', leaf('a'), leaf('b'), 0.99), AREA, GAP).tiles.get('b')?.width).toBe(MIN_TILE)
  })

  it('halves a pane too small for two minimum tiles', () => {
    const small: Rect = { left: 0, top: 0, width: 308, height: 100 }
    const { tiles } = layout(split('x', leaf('a'), leaf('b'), 0.1), small, GAP)
    expect(tiles.get('a')?.width).toBe(150)
    expect(tiles.get('b')?.width).toBe(150)
  })

  it('reports the path of nested splits', () => {
    const tree = split('x', leaf('a'), split('y', leaf('b'), leaf('c')))
    expect(layout(tree, AREA, GAP).splits.map((s) => s.path)).toEqual([[], ['b']])
  })

  it('lays out nothing for an empty tree', () => {
    expect(layout<string>(null, AREA, GAP)).toEqual({ tiles: new Map(), splits: [] })
  })
})

describe('removeTile', () => {
  it('gives the closed tile’s space to its sibling', () => {
    const tree = split('x', leaf('a'), split('y', leaf('b'), leaf('c')))
    expect(removeTile(tree, 'b')).toEqual(split('x', leaf('a'), leaf('c')))
    expect(removeTile(tree, 'a')).toEqual(split('y', leaf('b'), leaf('c')))
    expect(removeTile(leaf('a'), 'a')).toBeNull()
  })

  it('returns the same tree when the owner isn’t in it', () => {
    const tree = split('x', leaf('a'), leaf('b'))
    expect(removeTile(tree, 'z')).toBe(tree)
  })

  it('leaves() lists owners in order', () => {
    expect(leaves(split('x', leaf('a'), split('y', leaf('b'), leaf('c'))))).toEqual(['a', 'b', 'c'])
    expect(leaves(null)).toEqual([])
  })
})

describe('dropTile', () => {
  const tree = split('x', leaf('message'), split('y', leaf('c1'), leaf('c2')))

  it.each([
    ['left', split('x', leaf('c2'), leaf('message'))],
    ['right', split('x', leaf('message'), leaf('c2'))],
    ['top', split('y', leaf('c2'), leaf('message'))],
    ['bottom', split('y', leaf('message'), leaf('c2'))],
  ] as const)('on the %s zone splits the target there, taking that half', (zone, expected) => {
    expect(dropTile(tree, 'c2', 'message', zone)).toEqual(split('x', expected, leaf('c1')))
  })

  it('on the center swaps the two', () => {
    expect(dropTile(tree, 'c2', 'message', 'center')).toEqual(
      split('x', leaf('c2'), split('y', leaf('c1'), leaf('message'))),
    )
  })

  it('on itself changes nothing', () => {
    expect(dropTile(tree, 'c1', 'c1', 'left')).toBe(tree)
  })
})

describe('setRatio', () => {
  it('sets the share of the split at the path only', () => {
    const tree = split('x', leaf('a'), split('y', leaf('b'), leaf('c')))
    expect(setRatio(tree, ['b'], 0.25)).toEqual(split('x', leaf('a'), split('y', leaf('b'), leaf('c'), 0.25)))
    expect(setRatio(tree, [], 0.7)).toEqual(split('x', leaf('a'), split('y', leaf('b'), leaf('c')), 0.7))
    expect(setRatio(leaf('a'), [], 0.7)).toEqual(leaf('a'))
  })
})

describe('zoneAt', () => {
  const rect: Rect = { left: 100, top: 100, width: 200, height: 100 }

  it.each([
    [200, 150, 'center'],
    [110, 150, 'left'],
    [290, 150, 'right'],
    [200, 105, 'top'],
    [200, 195, 'bottom'],
    // The outer 30% on each side is an edge zone.
    [159, 150, 'left'],
    [161, 150, 'center'],
  ] as const)('(%i, %i) is %s', (x, y, zone) => {
    expect(zoneAt(rect, x, y)).toBe(zone)
  })
})

describe('canAdd', () => {
  it('allows four tiles at most', () => {
    expect(MAX_TILES).toBe(4)
  })

  it.each([
    ['an empty area', null, true],
    ['three tiles', split('x', leaf('a'), split('y', leaf('b'), leaf('c'))), true],
    ['four tiles', split('x', split('y', leaf('a'), leaf('d')), split('y', leaf('b'), leaf('c'))), false],
  ] as const)('with %s is %s', (_name, tree, expected) => {
    expect(canAdd<string>(tree)).toBe(expected)
  })
})

describe('renameTile', () => {
  it('hands the tile to the new owner in the same place, keeping every split', () => {
    const tree = split('x', leaf('a'), split('y', leaf('b'), leaf('c'), 0.3), 0.6)
    const renamed = renameTile(tree, 'b', 'z')
    expect(renamed).toEqual(split('x', leaf('a'), split('y', leaf('z'), leaf('c'), 0.3), 0.6))
    expect(layout(renamed, AREA, GAP).tiles.get('z')).toEqual(layout(tree, AREA, GAP).tiles.get('b'))
  })

  it('changes nothing for an owner not in the tree, and keeps an empty tree empty', () => {
    const tree = split('x', leaf('a'), leaf('b'))
    expect(renameTile(tree, 'q', 'z')).toEqual(tree)
    expect(renameTile<string>(null, 'a', 'z')).toBeNull()
  })
})
