// Calendars and events on each account's CalDAV server and on linked calendar accounts, calendar
// subscriptions, import and export, phone setup, and answering invitations from mail.
import type {
  Calendar,
  CalendarEvent,
  CalendarEventInput,
  CalendarImportResult,
  CalendarInput,
  CalendarLink,
  CalendarLinkInput,
  CalendarPhoneLink,
  CalendarsResponse,
  CalendarSubscription,
  EventColor,
  EventScope,
  Invitation,
  SubscriptionEvents,
} from './types'
import { DEFAULT_BASE_URL, authorizedFetch, throwApiError } from './core'

/** Whose calendars a route acts on: a mail account's id, or a linked calendar account. Linked
 * accounts answer every calendar and event route the same way under their own path. */
export type CalendarOwner = string | { linkId: string }

function accountUrl(accountId: string, baseUrl: string): string {
  return `${baseUrl}/api/v1/accounts/${encodeURIComponent(accountId)}`
}

function linksUrl(baseUrl: string): string {
  return `${baseUrl}/api/v1/calendar-links`
}

function subscriptionsUrl(baseUrl: string): string {
  return `${baseUrl}/api/v1/calendar-subscriptions`
}

function ownerUrl(owner: CalendarOwner, baseUrl: string): string {
  return typeof owner === 'string' ? accountUrl(owner, baseUrl) : `${linksUrl(baseUrl)}/${encodeURIComponent(owner.linkId)}`
}

const jsonHeaders = { 'Content-Type': 'application/json' }

function scopeQuery(scope: EventScope | undefined, etag?: string): string {
  const query = new URLSearchParams()
  if (scope) {
    query.set('scope', scope.scope)
    if (scope.occurrence !== undefined) query.set('occurrence', scope.occurrence)
  }
  if (etag !== undefined) query.set('etag', etag)
  const text = query.toString()
  return text === '' ? '' : `?${text}`
}

/** GET …/calendars; `available: false` when the account has no calendar server. */
export async function listCalendars(owner: CalendarOwner, baseUrl: string = DEFAULT_BASE_URL): Promise<CalendarsResponse> {
  const response = await authorizedFetch(`${ownerUrl(owner, baseUrl)}/calendars`, {}, baseUrl)
  if (!response.ok) await throwApiError(response)
  return (await response.json()) as CalendarsResponse
}

/** POST …/calendars: a new calendar for events. */
export async function createCalendar(
  owner: CalendarOwner,
  input: { name: string; color: CalendarInput['color'] },
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<Calendar> {
  const response = await authorizedFetch(
    `${ownerUrl(owner, baseUrl)}/calendars`,
    { method: 'POST', headers: jsonHeaders, body: JSON.stringify(input) },
    baseUrl,
  )
  if (!response.ok) await throwApiError(response)
  return (await response.json()) as Calendar
}

/** PATCH …/calendars/{id}: rename, recolour or both. */
export async function updateCalendar(
  owner: CalendarOwner,
  calendarId: string,
  input: CalendarInput,
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<Calendar> {
  const response = await authorizedFetch(
    `${ownerUrl(owner, baseUrl)}/calendars/${encodeURIComponent(calendarId)}`,
    { method: 'PATCH', headers: jsonHeaders, body: JSON.stringify(input) },
    baseUrl,
  )
  if (!response.ok) await throwApiError(response)
  return (await response.json()) as Calendar
}

/** DELETE …/calendars/{id}: the calendar and its events; the account's last writable one is
 * `ApiError` 409 `last_calendar`. */
export async function deleteCalendar(owner: CalendarOwner, calendarId: string, baseUrl: string = DEFAULT_BASE_URL): Promise<void> {
  const response = await authorizedFetch(
    `${ownerUrl(owner, baseUrl)}/calendars/${encodeURIComponent(calendarId)}`,
    { method: 'DELETE' },
    baseUrl,
  )
  if (!response.ok) await throwApiError(response)
}

/** GET …/calendar/events: occurrences overlapping `from`–`to` (at most 62 days), sorted by start. */
export async function listEvents(
  owner: CalendarOwner,
  range: { from: string; to: string; calendars?: string[] },
  options: { signal?: AbortSignal } = {},
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<CalendarEvent[]> {
  const query = new URLSearchParams({ from: range.from, to: range.to })
  if (range.calendars) query.set('calendars', range.calendars.join(','))
  const response = await authorizedFetch(
    `${ownerUrl(owner, baseUrl)}/calendar/events?${query.toString()}`,
    { signal: options.signal },
    baseUrl,
  )
  if (!response.ok) await throwApiError(response)
  const { events } = (await response.json()) as { events: CalendarEvent[] }
  return events
}

/** POST …/calendar/events; with attendees, they are invited. */
export async function createEvent(
  owner: CalendarOwner,
  input: CalendarEventInput,
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<CalendarEvent> {
  const response = await authorizedFetch(
    `${ownerUrl(owner, baseUrl)}/calendar/events`,
    { method: 'POST', headers: jsonHeaders, body: JSON.stringify(input) },
    baseUrl,
  )
  if (!response.ok) await throwApiError(response)
  return (await response.json()) as CalendarEvent
}

/** PUT …/calendar/events/{id}; a stale `etag` is `ApiError` 409 `event_changed` carrying `event`. */
export async function updateEvent(
  owner: CalendarOwner,
  eventId: string,
  input: CalendarEventInput & { etag: string },
  scope: EventScope = { scope: 'all' },
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<CalendarEvent> {
  const response = await authorizedFetch(
    `${ownerUrl(owner, baseUrl)}/calendar/events/${encodeURIComponent(eventId)}${scopeQuery(scope)}`,
    { method: 'PUT', headers: jsonHeaders, body: JSON.stringify(input) },
    baseUrl,
  )
  if (!response.ok) await throwApiError(response)
  return (await response.json()) as CalendarEvent
}

/** DELETE …/calendar/events/{id}; a stale `etag` is `ApiError` 409 `event_changed`. */
export async function deleteEvent(
  owner: CalendarOwner,
  eventId: string,
  etag: string,
  scope: EventScope = { scope: 'all' },
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<void> {
  const response = await authorizedFetch(
    `${ownerUrl(owner, baseUrl)}/calendar/events/${encodeURIComponent(eventId)}${scopeQuery(scope, etag)}`,
    { method: 'DELETE' },
    baseUrl,
  )
  if (!response.ok) await throwApiError(response)
}

function invitationUrl(accountId: string, folder: string, uid: number, baseUrl: string): string {
  return `${accountUrl(accountId, baseUrl)}/folders/${encodeURIComponent(folder)}/messages/${uid}/invitation`
}

/** POST …/messages/{uid}/invitation: answer, writing the event and mailing the organiser. A new
 * event goes to `calendarId` when given, else the account's first writable calendar. */
export async function answerInvitation(
  accountId: string,
  folder: string,
  uid: number,
  input: { answer: 'accepted' | 'tentative' | 'declined'; calendarId?: string },
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<Invitation> {
  const response = await authorizedFetch(
    invitationUrl(accountId, folder, uid, baseUrl),
    { method: 'POST', headers: jsonHeaders, body: JSON.stringify(input) },
    baseUrl,
  )
  if (!response.ok) await throwApiError(response)
  const { invitation } = (await response.json()) as { invitation: Invitation }
  return invitation
}

/** POST …/messages/{uid}/invitation/apply: a reply's answer, a cancellation, or an organiser's update. */
export async function applyInvitation(
  accountId: string,
  folder: string,
  uid: number,
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<Invitation> {
  const response = await authorizedFetch(`${invitationUrl(accountId, folder, uid, baseUrl)}/apply`, { method: 'POST' }, baseUrl)
  if (!response.ok) await throwApiError(response)
  const { invitation } = (await response.json()) as { invitation: Invitation }
  return invitation
}

/** POST …/calendars/{id}/import with an `.ics` file: events with a UID already there replace it,
 * others are added; no invitation is mailed. */
export async function importCalendar(
  owner: CalendarOwner,
  calendarId: string,
  file: Blob,
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<CalendarImportResult> {
  const body = new FormData()
  body.append('file', file)
  const response = await authorizedFetch(
    `${ownerUrl(owner, baseUrl)}/calendars/${encodeURIComponent(calendarId)}/import`,
    { method: 'POST', body },
    baseUrl,
  )
  if (!response.ok) await throwApiError(response)
  return (await response.json()) as CalendarImportResult
}

/** GET …/calendars/{id}/export: every event as one `.ics` file. Saved through
 * `downloadAuthorizedFile`, since it needs the access token. */
export function calendarExportUrl(owner: CalendarOwner, calendarId: string, baseUrl: string = DEFAULT_BASE_URL): string {
  return `${ownerUrl(owner, baseUrl)}/calendars/${encodeURIComponent(calendarId)}/export`
}

/** POST …/calendar/phone-link: a setup link for a phone, which needs no sign-in and lapses at
 * `expiresAt`. Opened on a device, the server answers with what that device installs. */
export async function requestPhoneLink(accountId: string, baseUrl: string = DEFAULT_BASE_URL): Promise<CalendarPhoneLink> {
  const response = await authorizedFetch(`${accountUrl(accountId, baseUrl)}/calendar/phone-link`, { method: 'POST' }, baseUrl)
  if (!response.ok) await throwApiError(response)
  return (await response.json()) as CalendarPhoneLink
}

/** POST …/calendar/access: where to send the browser for a Google account to allow calendar
 * access. Any other account is `ApiError` 409 `not_a_google_account`. */
export async function requestCalendarAccess(accountId: string, baseUrl: string = DEFAULT_BASE_URL): Promise<string> {
  const response = await authorizedFetch(`${accountUrl(accountId, baseUrl)}/calendar/access`, { method: 'POST' }, baseUrl)
  if (!response.ok) await throwApiError(response)
  const { url } = (await response.json()) as { url: string }
  return url
}

/** GET /api/v1/calendar-links: the calendar accounts linked without mail, in the order linked. */
export async function listCalendarLinks(baseUrl: string = DEFAULT_BASE_URL): Promise<CalendarLink[]> {
  const response = await authorizedFetch(linksUrl(baseUrl), {}, baseUrl)
  if (!response.ok) await throwApiError(response)
  const { links } = (await response.json()) as { links: CalendarLink[] }
  return links
}

/** POST /api/v1/calendar-links, after the server checked the sign-in. Nothing found is
 * `calendar_server_not_found` (`field: url`); a refused sign-in `sign_in_failed`. */
export async function createCalendarLink(input: CalendarLinkInput, baseUrl: string = DEFAULT_BASE_URL): Promise<CalendarLink> {
  const response = await authorizedFetch(
    linksUrl(baseUrl),
    { method: 'POST', headers: jsonHeaders, body: JSON.stringify(input) },
    baseUrl,
  )
  if (!response.ok) await throwApiError(response)
  return (await response.json()) as CalendarLink
}

/** PATCH /api/v1/calendar-links/{id}: a new password, checked first (`sign_in_failed`). */
export async function updateCalendarLinkPassword(
  linkId: string,
  password: string,
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<CalendarLink> {
  const response = await authorizedFetch(
    `${linksUrl(baseUrl)}/${encodeURIComponent(linkId)}`,
    { method: 'PATCH', headers: jsonHeaders, body: JSON.stringify({ password }) },
    baseUrl,
  )
  if (!response.ok) await throwApiError(response)
  return (await response.json()) as CalendarLink
}

/** DELETE /api/v1/calendar-links/{id}; nothing changes on the calendar server. */
export async function deleteCalendarLink(linkId: string, baseUrl: string = DEFAULT_BASE_URL): Promise<void> {
  const response = await authorizedFetch(`${linksUrl(baseUrl)}/${encodeURIComponent(linkId)}`, { method: 'DELETE' }, baseUrl)
  if (!response.ok) await throwApiError(response)
}

/** GET /api/v1/calendar-subscriptions. */
export async function listCalendarSubscriptions(baseUrl: string = DEFAULT_BASE_URL): Promise<CalendarSubscription[]> {
  const response = await authorizedFetch(subscriptionsUrl(baseUrl), {}, baseUrl)
  if (!response.ok) await throwApiError(response)
  const { subscriptions } = (await response.json()) as { subscriptions: CalendarSubscription[] }
  return subscriptions
}

/** POST /api/v1/calendar-subscriptions, fetched once first: `feed_unreachable` or `not_a_calendar`
 * when that fails. */
export async function createCalendarSubscription(
  input: { url: string; name: string; color: EventColor | null },
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<CalendarSubscription> {
  const response = await authorizedFetch(
    subscriptionsUrl(baseUrl),
    { method: 'POST', headers: jsonHeaders, body: JSON.stringify(input) },
    baseUrl,
  )
  if (!response.ok) await throwApiError(response)
  return (await response.json()) as CalendarSubscription
}

/** PATCH /api/v1/calendar-subscriptions/{id}: rename, recolour or both. */
export async function updateCalendarSubscription(
  subscriptionId: string,
  input: { name?: string; color?: EventColor | null },
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<CalendarSubscription> {
  const response = await authorizedFetch(
    `${subscriptionsUrl(baseUrl)}/${encodeURIComponent(subscriptionId)}`,
    { method: 'PATCH', headers: jsonHeaders, body: JSON.stringify(input) },
    baseUrl,
  )
  if (!response.ok) await throwApiError(response)
  return (await response.json()) as CalendarSubscription
}

/** DELETE /api/v1/calendar-subscriptions/{id}. */
export async function deleteCalendarSubscription(subscriptionId: string, baseUrl: string = DEFAULT_BASE_URL): Promise<void> {
  const response = await authorizedFetch(
    `${subscriptionsUrl(baseUrl)}/${encodeURIComponent(subscriptionId)}`,
    { method: 'DELETE' },
    baseUrl,
  )
  if (!response.ok) await throwApiError(response)
}

/** GET /api/v1/calendar-subscriptions/{id}/events: read-only occurrences in `from`–`to` (at most 62
 * days); `stale` when the last refresh failed. No copy at all is `ApiError` 502 `feed_unreachable`. */
export async function listSubscriptionEvents(
  subscriptionId: string,
  range: { from: string; to: string },
  options: { signal?: AbortSignal } = {},
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<SubscriptionEvents> {
  const query = new URLSearchParams({ from: range.from, to: range.to })
  const response = await authorizedFetch(
    `${subscriptionsUrl(baseUrl)}/${encodeURIComponent(subscriptionId)}/events?${query.toString()}`,
    { signal: options.signal },
    baseUrl,
  )
  if (!response.ok) await throwApiError(response)
  return (await response.json()) as SubscriptionEvents
}
