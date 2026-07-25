/**
 * Typed fetch wrappers for the REST contract documented in
 * specs/002-existing-mailso-protocol-core/contracts/rest-api.md — that document is the
 * source of truth for every URL shape, JSON shape, and error taxonomy used here.
 *
 * Base URL defaults to `import.meta.env.VITE_API_BASE_URL` (see frontend/.env.development)
 * but can be overridden per-call, primarily for tests.
 */
import type { ApiErrorBody, ApiErrorCode, Folder, MessageSummary } from '@/lib/api-types'

const DEFAULT_BASE_URL = import.meta.env.VITE_API_BASE_URL

/** Thrown by the wrappers below on any non-2xx response. */
export class ApiError extends Error {
  readonly status: number
  readonly code: ApiErrorCode | undefined

  constructor({
    status,
    code,
    message,
  }: {
    status: number
    code: ApiErrorCode | undefined
    message: string
  }) {
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.code = code
  }
}

function isApiErrorBody(value: unknown): value is ApiErrorBody {
  return (
    typeof value === 'object' &&
    value !== null &&
    'error' in value &&
    typeof (value as { error: unknown }).error === 'string'
  )
}

async function throwApiError(response: Response): Promise<never> {
  let parsed: unknown
  try {
    parsed = await response.json()
  } catch {
    throw new ApiError({
      status: response.status,
      code: undefined,
      message: `Request failed with status ${response.status}`,
    })
  }

  if (isApiErrorBody(parsed)) {
    throw new ApiError({
      status: response.status,
      code: parsed.error,
      message: parsed.message ?? `Request failed with status ${response.status}`,
    })
  }

  throw new ApiError({
    status: response.status,
    code: undefined,
    message: `Request failed with status ${response.status}`,
  })
}

/**
 * GET /api/v1/accounts/{accountID}/folders
 */
export async function listFolders(accountId: string, baseUrl: string = DEFAULT_BASE_URL): Promise<Folder[]> {
  const response = await fetch(`${baseUrl}/api/v1/accounts/${encodeURIComponent(accountId)}/folders`)
  if (!response.ok) {
    await throwApiError(response)
  }
  const body = (await response.json()) as { folders: Folder[] }
  return body.folders
}

/**
 * GET /api/v1/accounts/{accountID}/folders/{folder}/messages?limit=&before=
 */
export async function listMessages(
  accountId: string,
  folder: string,
  window: { limit?: number; before?: number },
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<MessageSummary[]> {
  const params = new URLSearchParams()
  if (window.limit !== undefined) {
    params.set('limit', String(window.limit))
  }
  if (window.before !== undefined) {
    params.set('before', String(window.before))
  }
  const query = params.toString()
  const url = `${baseUrl}/api/v1/accounts/${encodeURIComponent(accountId)}/folders/${encodeURIComponent(folder)}/messages${query ? `?${query}` : ''}`

  const response = await fetch(url)
  if (!response.ok) {
    await throwApiError(response)
  }
  const body = (await response.json()) as { messages: MessageSummary[] }
  return body.messages
}

/**
 * Builds the URL for GET /api/v1/accounts/{accountID}/folders/{folder}/messages/{uid}/parts/{partPath}
 * for streaming consumption (e.g. an anchor/iframe `src` or a `fetch` + `ReadableStream`
 * caller). This function does not fetch — per Constitution Principle I, the client must
 * not buffer the body either.
 */
export function fetchBodyPartUrl(
  accountId: string,
  folder: string,
  uid: number,
  partPath: string,
  baseUrl: string = DEFAULT_BASE_URL,
): string {
  const resolvedPartPath = partPath === '' ? '-' : partPath
  return `${baseUrl}/api/v1/accounts/${encodeURIComponent(accountId)}/folders/${encodeURIComponent(folder)}/messages/${uid}/parts/${resolvedPartPath}`
}
