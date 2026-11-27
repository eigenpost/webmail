import { isPushTarget, type PushTarget } from '../lib/push-target'

/** What the server sends in each push. */
export interface PushPayload {
  kind: 'arrived' | 'reauth'
  title: string
  body: string
  tag: string
  badge: number
  open: PushTarget | null
}

/** The payload from its JSON text, or null when it isn't one; a missing body or badge is allowed. */
export function parsePushPayload(text: string): PushPayload | null {
  let value: unknown
  try {
    value = JSON.parse(text)
  } catch (error) {
    console.warn('service worker: push payload is not JSON', error)
    return null
  }
  if (typeof value !== 'object' || value === null) return null
  const data = value as Record<string, unknown>
  if ((data.kind !== 'arrived' && data.kind !== 'reauth') || typeof data.title !== 'string') return null
  return {
    kind: data.kind,
    title: data.title,
    body: typeof data.body === 'string' ? data.body : '',
    tag: typeof data.tag === 'string' ? data.tag : data.kind,
    badge: typeof data.badge === 'number' && data.badge >= 0 ? data.badge : 0,
    open: isPushTarget(data.open) ? data.open : null,
  }
}

/**
 * Apple's browsers stop delivering pushes to a site that receives one without showing a notification,
 * so there every push is shown, even over an open window. Every browser on iPhone and iPad is WebKit;
 * on a Mac only Safari has the rule (an iPad asking for desktop pages also says Macintosh and Safari).
 */
export function mustAlwaysShow(userAgent: string): boolean {
  if (/iPhone|iPad|iPod/.test(userAgent)) return true
  return /Macintosh/.test(userAgent) && !/Chrome|Chromium|Firefox|Edg\//.test(userAgent)
}

/** The page a tap opens when no window is open: the message, or the mail when several arrived. */
export function openPath(target: PushTarget | null): string {
  if (!target) return '/mail'
  const folder = `/mail/${encodeURIComponent(target.folder)}`
  return target.uid === undefined ? folder : `${folder}/${target.uid}`
}
