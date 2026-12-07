/**
 * The tab's title and icon carry the unread total of the notified folders: "(N) Name", and
 * the tab's icon as `/brand.js` chose it (the brand's favicon, else its icon, else Eigenpost's) with a
 * dot drawn over it. The number stays in the title: drawn on a 16-pixel icon it covered the logo.
 * At 0 both go back to what `/brand.js` sets.
 */
import { brand } from '@eigenpost/session/brand'

const SIZE = 64
const BADGE_FILL = '#e5484d'
const DOT_RADIUS = 10
// A clear ring cut around the dot, so it reads against any icon colour.
const DOT_GAP = 4

export function tabTitle(total: number): string {
  return total > 0 ? `(${total}) ${brand.name}` : brand.name
}

function iconLink(): HTMLLinkElement | null {
  return document.querySelector<HTMLLinkElement>('link[rel="icon"]')
}

/** The icon `/brand.js` chose: the brand's favicon, else its icon, else Eigenpost's. */
function baseIcon(): { href: string; type: string } {
  const href = brand.tabIconUrl
  return href === '/favicon.svg' ? { href, type: 'image/svg+xml' } : { href, type: '' }
}

const images = new Map<string, Promise<HTMLImageElement>>()

function loadImage(href: string): Promise<HTMLImageElement> {
  let image = images.get(href)
  if (!image) {
    image = new Promise((resolve, reject) => {
      const element = new Image()
      element.onload = () => resolve(element)
      element.onerror = () => reject(new Error(`Loading the tab icon ${href} failed`))
      element.src = href
    })
    // A failure is retried next time rather than remembered.
    image.catch(() => images.delete(href))
    images.set(href, image)
  }
  return image
}

function drawDot(image: HTMLImageElement): string | null {
  const canvas = document.createElement('canvas')
  canvas.width = SIZE
  canvas.height = SIZE
  const context = canvas.getContext('2d')
  if (!context) return null
  context.drawImage(image, 0, 0, SIZE, SIZE)
  // Top right, where app icons carry their unread mark.
  const x = SIZE - DOT_RADIUS
  const y = DOT_RADIUS
  context.globalCompositeOperation = 'destination-out'
  context.beginPath()
  context.arc(x, y, DOT_RADIUS + DOT_GAP, 0, 2 * Math.PI)
  context.fill()
  context.globalCompositeOperation = 'source-over'
  context.fillStyle = BADGE_FILL
  context.beginPath()
  context.arc(x, y, DOT_RADIUS, 0, 2 * Math.PI)
  context.fill()
  return canvas.toDataURL('image/png')
}

// Only the latest call may set the icon: an older one's image can load after it.
let generation = 0

/** The installed app's icon carries the same number, where the system shows badges. */
function showAppBadge(total: number): void {
  if (!('setAppBadge' in navigator) || !('clearAppBadge' in navigator)) return
  const done = total > 0 ? navigator.setAppBadge(total) : navigator.clearAppBadge()
  done.catch((err: unknown) => console.warn('App badge skipped', err))
}

export function showTabTotal(total: number): void {
  document.title = tabTitle(total)
  showAppBadge(total)
  const link = iconLink()
  if (!link) return
  const base = baseIcon()
  const current = ++generation
  if (total <= 0) {
    link.type = base.type
    link.href = base.href
    return
  }
  loadImage(base.href).then(
    (image) => {
      if (current !== generation) return
      let badged: string | null
      try {
        badged = drawDot(image)
      } catch (err) {
        // A logo from another origin can't be read back from a canvas; the title still counts.
        console.warn('Drawing the tab badge failed', err)
        return
      }
      if (badged === null) return
      link.type = 'image/png'
      link.href = badged
    },
    (err: unknown) => console.warn('Tab badge skipped', err),
  )
}

/** With notifications off there's no stream to count, so the tab shows the open account's Inbox
 * unread, as it did before notifications counted every account. The mail screen sets it. */
let inboxUnread = 0
const inboxListeners = new Set<() => void>()

export function setInboxUnread(unseen: number): void {
  if (unseen === inboxUnread) return
  inboxUnread = unseen
  inboxListeners.forEach((listener) => listener())
}

export function readInboxUnread(): number {
  return inboxUnread
}

export function subscribeInboxUnread(listener: () => void): () => void {
  inboxListeners.add(listener)
  return () => inboxListeners.delete(listener)
}
