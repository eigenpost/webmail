/** The tab's title and icon carry the unread total. */
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import {
  readInboxUnread,
  setInboxUnread,
  showTabTotal,
  subscribeInboxUnread,
  tabTitle,
} from '@/lib/tab-badge'

interface Drawn {
  roundRect: [number, number, number, number]
  text: string
}

let drawn: Drawn[] = []

/** A 2D context that records the badge it draws; text is 10 px per character. */
function fakeContext(): CanvasRenderingContext2D {
  let rect: [number, number, number, number] = [0, 0, 0, 0]
  return {
    drawImage: () => {},
    measureText: (text: string) => ({ width: text.length * 10 }),
    beginPath: () => {},
    roundRect: (x: number, y: number, w: number, h: number) => {
      rect = [x, y, w, h]
    },
    fill: () => {},
    fillText: (text: string) => drawn.push({ roundRect: rect, text }),
  } as unknown as CanvasRenderingContext2D
}

/** An image that loads as soon as its source is set. */
class LoadingImage {
  onload: (() => void) | null = null
  onerror: (() => void) | null = null
  set src(_value: string) {
    queueMicrotask(() => this.onload?.())
  }
}

function icon(): HTMLLinkElement {
  const link = document.querySelector<HTMLLinkElement>('link[rel="icon"]')
  if (!link) throw new Error('no icon link')
  return link
}

describe('tab badge', () => {
  beforeEach(() => {
    drawn = []
    document.head.innerHTML = '<link rel="icon" type="image/svg+xml" href="/favicon.svg" />'
    vi.stubGlobal('Image', LoadingImage)
    vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockImplementation(
      fakeContext as unknown as HTMLCanvasElement['getContext'],
    )
    vi.spyOn(HTMLCanvasElement.prototype, 'toDataURL').mockReturnValue('data:image/png;base64,badge')
  })

  afterEach(() => {
    vi.unstubAllGlobals()
    vi.restoreAllMocks()
    window.eigenpostBrand = undefined
    document.head.innerHTML = ''
  })

  it('titles the tab "(N) Name", and the name alone at 0', () => {
    expect(tabTitle(3)).toBe('(3) Eigenpost')
    expect(tabTitle(0)).toBe('Eigenpost')
    window.eigenpostBrand = { name: 'Example Co', light: null, dark: null }
    expect(tabTitle(120)).toBe('(120) Example Co')
  })

  it('draws the count top right and sets the badged icon', async () => {
    showTabTotal(5)
    expect(document.title).toBe('(5) Eigenpost')
    await vi.waitFor(() => expect(icon().getAttribute('href')).toBe('data:image/png;base64,badge'))
    expect(icon().type).toBe('image/png')
    const [{ roundRect, text }] = drawn
    expect(text).toBe('5')
    const [x, y, width] = roundRect
    expect(y).toBe(0)
    expect(x + width).toBe(64)
  })

  it('draws 99+ above 99', async () => {
    showTabTotal(150)
    await vi.waitFor(() => expect(drawn).toHaveLength(1))
    expect(drawn[0].text).toBe('99+')
    expect(document.title).toBe('(150) Eigenpost')
  })

  it('restores the brand icon at 0', async () => {
    // The tab shows the brand's favicon, never its wide logo.
    window.eigenpostBrand = { name: 'Example Co', logoUrl: '/brand/logo/abc', faviconUrl: '/brand/favicon/def', light: null, dark: null }
    showTabTotal(2)
    await vi.waitFor(() => expect(icon().getAttribute('href')).toBe('data:image/png;base64,badge'))
    showTabTotal(0)
    expect(icon().getAttribute('href')).toBe('/brand/favicon/def')
    expect(document.title).toBe('Example Co')
    window.eigenpostBrand = undefined
    showTabTotal(0)
    expect(icon().getAttribute('href')).toBe('/favicon.svg')
    expect(icon().type).toBe('image/svg+xml')
  })

  it('lets only the latest call set the icon', async () => {
    showTabTotal(4)
    showTabTotal(0)
    await Promise.resolve()
    await Promise.resolve()
    expect(drawn).toHaveLength(0)
    expect(icon().getAttribute('href')).toBe('/favicon.svg')
  })

  it("keeps the count in the title when a canvas can't be read back", async () => {
    vi.spyOn(HTMLCanvasElement.prototype, 'toDataURL').mockImplementation(() => {
      throw new DOMException('tainted', 'SecurityError')
    })
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
    showTabTotal(7)
    await vi.waitFor(() => expect(warn).toHaveBeenCalled())
    expect(document.title).toBe('(7) Eigenpost')
    expect(icon().getAttribute('href')).toBe('/favicon.svg')
  })

  describe('app badge', () => {
    afterEach(() => {
      Reflect.deleteProperty(navigator, 'setAppBadge')
      Reflect.deleteProperty(navigator, 'clearAppBadge')
    })

    function stubBadgeApi() {
      const setAppBadge = vi.fn(() => Promise.resolve())
      const clearAppBadge = vi.fn(() => Promise.resolve())
      Object.defineProperty(navigator, 'setAppBadge', { value: setAppBadge, configurable: true })
      Object.defineProperty(navigator, 'clearAppBadge', { value: clearAppBadge, configurable: true })
      return { setAppBadge, clearAppBadge }
    }

    it('sets the count, and clears it at 0', () => {
      const { setAppBadge, clearAppBadge } = stubBadgeApi()
      showTabTotal(3)
      expect(setAppBadge).toHaveBeenCalledWith(3)
      expect(clearAppBadge).not.toHaveBeenCalled()
      showTabTotal(0)
      expect(clearAppBadge).toHaveBeenCalledTimes(1)
      expect(setAppBadge).toHaveBeenCalledTimes(1)
    })

    it('warns when the system refuses the badge', async () => {
      const { setAppBadge } = stubBadgeApi()
      setAppBadge.mockImplementation(() => Promise.reject(new DOMException('denied', 'NotAllowedError')))
      const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
      showTabTotal(2)
      await vi.waitFor(() => expect(warn).toHaveBeenCalledWith('App badge skipped', expect.any(DOMException)))
    })

    it('still titles the tab where the API is absent', () => {
      expect('setAppBadge' in navigator).toBe(false)
      showTabTotal(4)
      expect(document.title).toBe('(4) Eigenpost')
      showTabTotal(0)
      expect(document.title).toBe('Eigenpost')
    })
  })

  it('keeps the Inbox unread for when notifications are off, telling listeners of changes', () => {
    const listener = vi.fn()
    const unsubscribe = subscribeInboxUnread(listener)
    setInboxUnread(6)
    setInboxUnread(6)
    expect(readInboxUnread()).toBe(6)
    expect(listener).toHaveBeenCalledTimes(1)
    unsubscribe()
    setInboxUnread(0)
    expect(listener).toHaveBeenCalledTimes(1)
  })
})
