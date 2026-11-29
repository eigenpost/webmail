// Assistant connections: the Settings side of the MCP server.
import type {
  AssistantActivityPage,
  AssistantConnection,
  AssistantList,
  AssistantPermission,
  ConsentAnswer,
  ConsentRequest,
  CreatedAssistant,
} from '@/lib/api-types'
import { DEFAULT_BASE_URL, authorizedFetch, throwApiError } from './core'

/** Sends `init` (JSON when it has a body) to `path` and returns the reply's JSON, or throws `ApiError`. */
async function assistantRequest<T>(path: string, init: RequestInit, baseUrl: string): Promise<T> {
  const response = await authorizedFetch(
    `${baseUrl}${path}`,
    { ...init, headers: init.body === undefined ? init.headers : { 'Content-Type': 'application/json' } },
    baseUrl,
  )
  if (!response.ok) {
    await throwApiError(response)
  }
  return (response.status === 204 ? undefined : await response.json()) as T
}

function connectionPath(id: string): string {
  return `/api/v1/assistants/${encodeURIComponent(id)}`
}

/** GET /api/v1/assistants. Every assistant call throws `ApiError` 404 `assistants_off` when the
 * operator turned assistants off for this person. */
export async function listAssistants(baseUrl: string = DEFAULT_BASE_URL): Promise<AssistantList> {
  return assistantRequest('/api/v1/assistants', {}, baseUrl)
}

/** POST /api/v1/assistants. 400 `invalid_name`, `invalid_permission` or `invalid_accounts`. */
export async function createAssistant(
  input: { name: string; permission: AssistantPermission; accountIds: string[] },
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<CreatedAssistant> {
  return assistantRequest('/api/v1/assistants', { method: 'POST', body: JSON.stringify(input) }, baseUrl)
}

/** PATCH /api/v1/assistants/{id} with only the fields that change. A revoked connection takes only
 * `name` (else 400 `revoked`). */
export async function updateAssistant(
  id: string,
  patch: { name?: string; permission?: AssistantPermission; accountIds?: string[] },
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<AssistantConnection> {
  return assistantRequest(connectionPath(id), { method: 'PATCH', body: JSON.stringify(patch) }, baseUrl)
}

/** POST /api/v1/assistants/{id}/revoke: refused from the next call on; there's no undoing it. */
export async function revokeAssistant(id: string, baseUrl: string = DEFAULT_BASE_URL): Promise<AssistantConnection> {
  return assistantRequest(`${connectionPath(id)}/revoke`, { method: 'POST' }, baseUrl)
}

/** DELETE /api/v1/assistants/{id}: the connection and its activity; its drafts stay. */
export async function deleteAssistant(id: string, baseUrl: string = DEFAULT_BASE_URL): Promise<void> {
  await assistantRequest(connectionPath(id), { method: 'DELETE' }, baseUrl)
}

/** GET /api/v1/assistants/{id}/activity, 50 a page, newest first; `before` is the last page's `next`. */
export async function listAssistantActivity(
  id: string,
  before?: number,
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<AssistantActivityPage> {
  const query = before === undefined ? '' : `?before=${String(before)}`
  return assistantRequest(`${connectionPath(id)}/activity${query}`, {}, baseUrl)
}

function consentPath(requestId: string): string {
  return `/api/v1/oauth/requests/${encodeURIComponent(requestId)}`
}

/** GET /api/v1/oauth/requests/{id}: the pending sign-in request. 404 `request_expired` once it's gone
 * (10 minutes, or already answered). */
export async function getConsentRequest(requestId: string, baseUrl: string = DEFAULT_BASE_URL): Promise<ConsentRequest> {
  return assistantRequest(consentPath(requestId), {}, baseUrl)
}

/** POST /api/v1/oauth/requests/{id}/approve: makes the connection, named after the client. 400
 * `invalid_accounts` or `invalid_permission` as connection create. */
export async function approveConsentRequest(
  requestId: string,
  input: { accountIds: string[]; permission: AssistantPermission },
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<ConsentAnswer> {
  return assistantRequest(`${consentPath(requestId)}/approve`, { method: 'POST', body: JSON.stringify(input) }, baseUrl)
}

/** POST /api/v1/oauth/requests/{id}/deny: no connection; the answer sends the assistant `access_denied`. */
export async function denyConsentRequest(requestId: string, baseUrl: string = DEFAULT_BASE_URL): Promise<ConsentAnswer> {
  return assistantRequest(`${consentPath(requestId)}/deny`, { method: 'POST' }, baseUrl)
}
