/**
 * The link that opens DAVx5, Android's calendar sync app, with the account filled in: `davx5://`, the
 * URL-escaped user name, `@`, then the calendar address's host (with its port) and path. The
 * backend never builds it; docs/api/calendar.md pins it with vectors.
 */
import type { CalendarSync } from '@imapio/api/types'

export function davx5Link(sync: CalendarSync): string {
  const url = new URL(sync.url)
  return `davx5://${encodeURIComponent(sync.username)}@${url.host}${url.pathname}`
}
