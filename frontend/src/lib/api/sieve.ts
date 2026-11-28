// Server-side filters, auto-reply and raw Sieve scripts.
import type {
  AutoReply,
  AutoReplyInput,
  FiltersResponse,
  Rule,
  ScriptSummary,
  SieveScript,
} from '@/lib/api-types'
import { DEFAULT_BASE_URL, authorizedFetch, throwApiError } from './core'

/**
 * Reserved literal name (matching `deactivateAllName` in
 * `backend/internal/api/sieve_handlers.go`) that `activateScript` sends as `name` to
 * mean "deactivate Sieve processing entirely" (RFC 5804's `SETACTIVE ""`).
 */
export const DEACTIVATE_ALL_SCRIPT_NAME = '-'

function autoReplyUrl(accountId: string, baseUrl: string): string {
  return `${baseUrl}/api/v1/accounts/${encodeURIComponent(accountId)}/auto-reply`
}

/** GET /api/v1/accounts/{accountID}/auto-reply. */
export async function getAutoReply(
  accountId: string,
  baseUrl: string = DEFAULT_BASE_URL,
  signal?: AbortSignal,
): Promise<AutoReply> {
  const response = await authorizedFetch(autoReplyUrl(accountId, baseUrl), signal ? { signal } : {}, baseUrl)
  if (!response.ok) {
    await throwApiError(response)
  }
  return (await response.json()) as AutoReply
}

/** PUT /api/v1/accounts/{accountID}/auto-reply: answers with the auto-reply as read back. */
export async function saveAutoReply(
  accountId: string,
  input: AutoReplyInput,
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<AutoReply> {
  const response = await authorizedFetch(
    autoReplyUrl(accountId, baseUrl),
    { method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(input) },
    baseUrl,
  )
  if (!response.ok) {
    await throwApiError(response)
  }
  return (await response.json()) as AutoReply
}

function filtersUrl(accountId: string, baseUrl: string): string {
  return `${baseUrl}/api/v1/accounts/${encodeURIComponent(accountId)}/filters`
}

/** GET /api/v1/accounts/{accountID}/filters: the rules, what the server offers, and which script runs. */
export async function getFilters(
  accountId: string,
  baseUrl: string = DEFAULT_BASE_URL,
  signal?: AbortSignal,
): Promise<FiltersResponse> {
  const response = await authorizedFetch(filtersUrl(accountId, baseUrl), signal ? { signal } : {}, baseUrl)
  if (!response.ok) {
    await throwApiError(response)
  }
  return (await response.json()) as FiltersResponse
}

/** PUT /api/v1/accounts/{accountID}/filters: replaces every rule, in order; answers as `getFilters`. */
export async function putFilters(
  accountId: string,
  rules: Rule[],
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<FiltersResponse> {
  const response = await authorizedFetch(
    filtersUrl(accountId, baseUrl),
    { method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ rules }) },
    baseUrl,
  )
  if (!response.ok) {
    await throwApiError(response)
  }
  return (await response.json()) as FiltersResponse
}

/** POST /api/v1/accounts/{accountID}/filters/activate: makes Imapio's script the one that runs. */
export async function activateFilters(
  accountId: string,
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<FiltersResponse> {
  const response = await authorizedFetch(`${filtersUrl(accountId, baseUrl)}/activate`, { method: 'POST' }, baseUrl)
  if (!response.ok) {
    await throwApiError(response)
  }
  return (await response.json()) as FiltersResponse
}

function sieveScriptsUrl(accountId: string, baseUrl: string): string {
  return `${baseUrl}/api/v1/accounts/${encodeURIComponent(accountId)}/sieve/scripts`
}

/**
 * GET /api/v1/accounts/{accountID}/sieve/scripts
 *
 * `signal` aborts the request; the promise then rejects with the fetch's `AbortError`.
 */
export async function listScripts(
  accountId: string,
  baseUrl: string = DEFAULT_BASE_URL,
  signal?: AbortSignal,
): Promise<ScriptSummary[]> {
  const response = await authorizedFetch(sieveScriptsUrl(accountId, baseUrl), signal ? { signal } : {}, baseUrl)
  if (!response.ok) {
    await throwApiError(response)
  }
  const body = (await response.json()) as { scripts: ScriptSummary[] }
  return body.scripts
}

/**
 * GET /api/v1/accounts/{accountID}/sieve/scripts/{name}
 */
export async function getScript(
  accountId: string,
  name: string,
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<SieveScript> {
  const response = await authorizedFetch(
    `${sieveScriptsUrl(accountId, baseUrl)}/${encodeURIComponent(name)}`,
    {},
    baseUrl,
  )
  if (!response.ok) {
    await throwApiError(response)
  }
  return (await response.json()) as SieveScript
}

/**
 * PUT /api/v1/accounts/{accountID}/sieve/scripts/{name}
 *
 * Sends `content` as the raw request body with `Content-Type: application/sieve` — not
 * JSON-wrapped, per docs/api/filters-and-auto-reply.md#write-a-script. Resolves on `204 No
 * Content`; throws `ApiError` (`script_rejected` on `422`, among others) otherwise.
 */
export async function putScript(
  accountId: string,
  name: string,
  content: string,
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<void> {
  const response = await authorizedFetch(
    `${sieveScriptsUrl(accountId, baseUrl)}/${encodeURIComponent(name)}`,
    {
      method: 'PUT',
      headers: { 'Content-Type': 'application/sieve' },
      body: content,
    },
    baseUrl,
  )
  if (!response.ok) {
    await throwApiError(response)
  }
}

/**
 * DELETE /api/v1/accounts/{accountID}/sieve/scripts/{name}
 */
export async function deleteScript(
  accountId: string,
  name: string,
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<void> {
  const response = await authorizedFetch(
    `${sieveScriptsUrl(accountId, baseUrl)}/${encodeURIComponent(name)}`,
    { method: 'DELETE' },
    baseUrl,
  )
  if (!response.ok) {
    await throwApiError(response)
  }
}

/**
 * POST /api/v1/accounts/{accountID}/sieve/scripts/{name}/activate
 *
 * A falsy/empty `name` sends the reserved `DEACTIVATE_ALL_SCRIPT_NAME` ("-") literal,
 * matching the backend's `deactivateAllName` convention for "deactivate Sieve
 * processing entirely without deleting any script."
 */
export async function activateScript(
  accountId: string,
  name: string,
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<void> {
  const resolvedName = name ? name : DEACTIVATE_ALL_SCRIPT_NAME
  const response = await authorizedFetch(
    `${sieveScriptsUrl(accountId, baseUrl)}/${encodeURIComponent(resolvedName)}/activate`,
    { method: 'POST' },
    baseUrl,
  )
  if (!response.ok) {
    await throwApiError(response)
  }
}
