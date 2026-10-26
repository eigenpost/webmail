/**
 * Dwindle tiling for the reading pane (specs/021 R9, owner 2026-10-26: "feels like
 * Wayland"): the open message and each compose are tiles that share the pane. The
 * first tile takes half of the space along its longer side, the next half of what is
 * left, and so on; the last takes the rest. Nothing overlaps or floats.
 */

export interface Rect {
  left: number
  top: number
  width: number
  height: number
}

/** `count` tiles filling `area` with `gap` between them, in order. */
export function dwindle(count: number, area: Rect, gap: number): Rect[] {
  const tiles: Rect[] = []
  let rest = area
  for (let i = 0; i < count; i++) {
    if (i === count - 1) {
      tiles.push(rest)
      break
    }
    if (rest.width >= rest.height) {
      const width = Math.floor((rest.width - gap) / 2)
      tiles.push({ ...rest, width })
      rest = { ...rest, left: rest.left + width + gap, width: rest.width - width - gap }
    } else {
      const height = Math.floor((rest.height - gap) / 2)
      tiles.push({ ...rest, height })
      rest = { ...rest, top: rest.top + height + gap, height: rest.height - height - gap }
    }
  }
  return tiles
}
