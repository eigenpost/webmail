/** A `window.matchMedia` for tests that answers `(min-width: Npx)` and
 * `(max-width: Npx)` against a width the test sets, and fires `change` on every list
 * whose answer flips. Any other query never matches. Also sets `window.innerWidth`. */

type Listener = (event: MediaQueryListEvent) => void

function evaluate(query: string, width: number): boolean {
  const min = /\(min-width:\s*(\d+(?:\.\d+)?)px\)/.exec(query)
  const max = /\(max-width:\s*(\d+(?:\.\d+)?)px\)/.exec(query)
  if (!min && !max) return false
  if (min && width < Number(min[1])) return false
  if (max && width > Number(max[1])) return false
  return true
}

class FakeMediaQueryList extends EventTarget {
  readonly media: string
  onchange: Listener | null = null
  matches: boolean

  constructor(media: string, width: number) {
    super()
    this.media = media
    this.matches = evaluate(media, width)
  }

  addListener(listener: Listener) {
    this.addEventListener('change', listener as EventListener)
  }

  removeListener(listener: Listener) {
    this.removeEventListener('change', listener as EventListener)
  }

  /** Re-answers for `width`; fires `change` when the answer flipped. */
  update(width: number) {
    const matches = evaluate(this.media, width)
    if (matches === this.matches) return
    this.matches = matches
    const event = Object.assign(new Event('change'), { matches, media: this.media }) as MediaQueryListEvent
    this.onchange?.(event)
    this.dispatchEvent(event)
  }
}

export interface MatchMediaControl {
  /** Sets the viewport width and fires `change` where an answer flips. */
  setWidth: (width: number) => void
  /** Puts back the `matchMedia` and `innerWidth` found at install. */
  restore: () => void
}

export function installMatchMedia(width: number): MatchMediaControl {
  const originalMatchMedia = window.matchMedia
  const originalInnerWidth = window.innerWidth
  const lists: FakeMediaQueryList[] = []
  let current = width

  function setInnerWidth(value: number) {
    Object.defineProperty(window, 'innerWidth', { configurable: true, writable: true, value })
  }

  setInnerWidth(width)
  window.matchMedia = (query: string) => {
    const list = new FakeMediaQueryList(query, current)
    lists.push(list)
    return list as unknown as MediaQueryList
  }

  return {
    setWidth(next: number) {
      current = next
      setInnerWidth(next)
      for (const list of lists) list.update(next)
    },
    restore() {
      window.matchMedia = originalMatchMedia
      setInnerWidth(originalInnerWidth)
    },
  }
}
