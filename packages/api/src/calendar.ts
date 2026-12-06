// Calendars and events on each account's CalDAV server, and answering invitations from mail.
import type {
  Calendar,
  CalendarEvent,
  CalendarEventInput,
  CalendarInput,
  CalendarsResponse,
  EventScope,
  Invitation,
} from './types'
import { DEFAULT_BASE_URL, authorizedFetch, throwApiError } from './core'

function accountUrl(accountId: string, baseUrl: string): string {
  return `${baseUrl}/api/v1/accounts/${encodeURIComponent(accountId)}`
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
export async function listCalendars(accountId: string, baseUrl: string = DEFAULT_BASE_URL): Promise<CalendarsResponse> {
  const response = await authorizedFetch(`${accountUrl(accountId, baseUrl)}/calendars`, {}, baseUrl)
  if (!response.ok) await throwApiError(response)
  return (await response.json()) as CalendarsResponse
}

/** POST …/calendars: a new calendar for events. */
export async function createCalendar(
  accountId: string,
  input: { name: string; color: CalendarInput['color'] },
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<Calendar> {
  const response = await authorizedFetch(
    `${accountUrl(accountId, baseUrl)}/calendars`,
    { method: 'POST', headers: jsonHeaders, body: JSON.stringify(input) },
    baseUrl,
  )
  if (!response.ok) await throwApiError(response)
  return (await response.json()) as Calendar
}

/** PATCH …/calendars/{id}: rename, recolour or both. */
export async function updateCalendar(
  accountId: string,
  calendarId: string,
  input: CalendarInput,
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<Calendar> {
  const response = await authorizedFetch(
    `${accountUrl(accountId, baseUrl)}/calendars/${encodeURIComponent(calendarId)}`,
    { method: 'PATCH', headers: jsonHeaders, body: JSON.stringify(input) },
    baseUrl,
  )
  if (!response.ok) await throwApiError(response)
  return (await response.json()) as Calendar
}

/** DELETE …/calendars/{id}: the calendar and its events; the account's last writable one is
 * `ApiError` 409 `last_calendar`. */
export async function deleteCalendar(accountId: string, calendarId: string, baseUrl: string = DEFAULT_BASE_URL): Promise<void> {
  const response = await authorizedFetch(
    `${accountUrl(accountId, baseUrl)}/calendars/${encodeURIComponent(calendarId)}`,
    { method: 'DELETE' },
    baseUrl,
  )
  if (!response.ok) await throwApiError(response)
}

/** GET …/calendar/events: occurrences overlapping `from`–`to` (at most 62 days), sorted by start. */
export async function listEvents(
  accountId: string,
  range: { from: string; to: string; calendars?: string[] },
  options: { signal?: AbortSignal } = {},
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<CalendarEvent[]> {
  const query = new URLSearchParams({ from: range.from, to: range.to })
  if (range.calendars) query.set('calendars', range.calendars.join(','))
  const response = await authorizedFetch(
    `${accountUrl(accountId, baseUrl)}/calendar/events?${query.toString()}`,
    { signal: options.signal },
    baseUrl,
  )
  if (!response.ok) await throwApiError(response)
  const { events } = (await response.json()) as { events: CalendarEvent[] }
  return events
}

/** POST …/calendar/events; with attendees, they are invited. */
export async function createEvent(
  accountId: string,
  input: CalendarEventInput,
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<CalendarEvent> {
  const response = await authorizedFetch(
    `${accountUrl(accountId, baseUrl)}/calendar/events`,
    { method: 'POST', headers: jsonHeaders, body: JSON.stringify(input) },
    baseUrl,
  )
  if (!response.ok) await throwApiError(response)
  return (await response.json()) as CalendarEvent
}

/** PUT …/calendar/events/{id}; a stale `etag` is `ApiError` 409 `event_changed` carrying `event`. */
export async function updateEvent(
  accountId: string,
  eventId: string,
  input: CalendarEventInput & { etag: string },
  scope: EventScope = { scope: 'all' },
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<CalendarEvent> {
  const response = await authorizedFetch(
    `${accountUrl(accountId, baseUrl)}/calendar/events/${encodeURIComponent(eventId)}${scopeQuery(scope)}`,
    { method: 'PUT', headers: jsonHeaders, body: JSON.stringify(input) },
    baseUrl,
  )
  if (!response.ok) await throwApiError(response)
  return (await response.json()) as CalendarEvent
}

/** DELETE …/calendar/events/{id}; a stale `etag` is `ApiError` 409 `event_changed`. */
export async function deleteEvent(
  accountId: string,
  eventId: string,
  etag: string,
  scope: EventScope = { scope: 'all' },
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<void> {
  const response = await authorizedFetch(
    `${accountUrl(accountId, baseUrl)}/calendar/events/${encodeURIComponent(eventId)}${scopeQuery(scope, etag)}`,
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
