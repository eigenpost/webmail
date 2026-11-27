// Scheduled send.
import type { CancelScheduledResponse, ScheduledList, ScheduledMessageResponse } from '@/lib/api-types'
import { DEFAULT_BASE_URL, authorizedFetch, throwApiError } from './core'
import { composeRequestBody, type OutgoingComposeMessage } from './compose'

/**
 * POST /api/v1/accounts/{accountID}/scheduled
 *
 * Send's body plus `sendAt`: the message waits in the Scheduled folder and the server sends it
 * then. Throws `ApiError` 400 `invalid_request` for a time under a minute or over a year ahead,
 * and Send's own errors.
 */
export async function scheduleMessage(
  accountId: string,
  message: OutgoingComposeMessage & { sendAt: Date },
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<ScheduledMessageResponse> {
  const { sendAt, ...compose } = message
  const response = await authorizedFetch(
    `${baseUrl}/api/v1/accounts/${encodeURIComponent(accountId)}/scheduled`,
    {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ ...(await composeRequestBody(compose)), sendAt: sendAt.toISOString() }),
    },
    baseUrl,
  )
  if (!response.ok) await throwApiError(response)
  return (await response.json()) as ScheduledMessageResponse
}

/** GET /api/v1/accounts/{accountID}/scheduled: the account's scheduled messages, earliest first. */
export async function listScheduled(
  accountId: string,
  baseUrl: string = DEFAULT_BASE_URL,
  signal?: AbortSignal,
): Promise<ScheduledList> {
  const response = await authorizedFetch(
    `${baseUrl}/api/v1/accounts/${encodeURIComponent(accountId)}/scheduled`,
    signal ? { signal } : {},
    baseUrl,
  )
  if (!response.ok) await throwApiError(response)
  return (await response.json()) as ScheduledList
}

/** POST /api/v1/accounts/{accountID}/scheduled/{uid}/send (202): the scheduler sends it now, and
 * the result shows in the list afterwards. Throws 404 `not_found`, or 409 `schedule_busy` while
 * it is being sent. */
export async function sendScheduledNow(accountId: string, uid: number, baseUrl: string = DEFAULT_BASE_URL): Promise<void> {
  const response = await authorizedFetch(
    `${baseUrl}/api/v1/accounts/${encodeURIComponent(accountId)}/scheduled/${uid}/send`,
    { method: 'POST' },
    baseUrl,
  )
  if (!response.ok) await throwApiError(response)
}

/** POST /api/v1/accounts/{accountID}/scheduled/{uid}/cancel: the message moves back to Drafts as
 * `draftUid`. Throws 404 `not_found`, or 409 `schedule_busy` while it is being sent. */
export async function cancelScheduled(
  accountId: string,
  uid: number,
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<CancelScheduledResponse> {
  const response = await authorizedFetch(
    `${baseUrl}/api/v1/accounts/${encodeURIComponent(accountId)}/scheduled/${uid}/cancel`,
    { method: 'POST' },
    baseUrl,
  )
  if (!response.ok) await throwApiError(response)
  return (await response.json()) as CancelScheduledResponse
}
