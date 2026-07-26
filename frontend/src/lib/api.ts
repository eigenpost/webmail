/**
 * Typed fetch wrappers for the REST contract documented in
 * specs/002-existing-mailso-protocol-core/contracts/rest-api.md — that document is the
 * source of truth for every URL shape, JSON shape, and error taxonomy used here.
 *
 * Base URL defaults to `import.meta.env.VITE_API_BASE_URL` (see frontend/.env.development)
 * but can be overridden per-call, primarily for tests.
 */
import type {
  ApiErrorBody,
  ApiErrorCode,
  Folder,
  MessageSummary,
  SendMessageRequest,
  SendMessageResponse,
} from '@/lib/api-types'

const DEFAULT_BASE_URL = import.meta.env.VITE_API_BASE_URL

/** Thrown by the wrappers below on any non-2xx response. */
export class ApiError extends Error {
  readonly status: number
  readonly code: ApiErrorCode | undefined
  /** Only set when the server returned a 422 `send_rejected` body's `rejected` map. */
  readonly rejected: Record<string, string> | undefined

  constructor({
    status,
    code,
    message,
    rejected,
  }: {
    status: number
    code: ApiErrorCode | undefined
    message: string
    rejected?: Record<string, string>
  }) {
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.code = code
    this.rejected = rejected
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
      rejected: parsed.rejected,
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
/**
 * Caller-facing input to `sendMessage`: same shape as `SendMessageRequest`, but
 * attachment content is a raw `Blob`/`File` rather than pre-encoded base64 — encoding
 * is `sendMessage`'s job, not the caller's.
 */
export interface OutgoingComposeMessage {
  from: string
  to?: string[]
  cc?: string[]
  bcc?: string[]
  subject: string
  textBody?: string
  htmlBody?: string | null
  attachments?: { filename: string; mimeType: string; content: Blob | File }[]
}

/** Chunk size (bytes) for building the base64 string, to avoid blowing the call-stack
 * argument limit that a naive `String.fromCharCode(...bytes)` spread would hit on
 * large attachments. */
const BASE64_CHUNK_SIZE = 8192

async function blobToBase64(blob: Blob | File): Promise<string> {
  const buffer = await blob.arrayBuffer()
  const bytes = new Uint8Array(buffer)
  let binary = ''
  for (let offset = 0; offset < bytes.length; offset += BASE64_CHUNK_SIZE) {
    const chunk = bytes.subarray(offset, offset + BASE64_CHUNK_SIZE)
    binary += String.fromCharCode(...chunk)
  }
  return btoa(binary)
}

/**
 * POST /api/v1/accounts/{accountID}/messages
 *
 * Base64-encodes each attachment's `Blob`/`File` content client-side before placing it
 * in the JSON body (browser JSON has no streaming upload primitive). Returns the parsed
 * `SendMessageResponse` on 200, including the partial-rejection case — that's a
 * documented success outcome, not a thrown error.
 */
export async function sendMessage(
  accountId: string,
  message: OutgoingComposeMessage,
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<SendMessageResponse> {
  const attachments = message.attachments
    ? await Promise.all(
        message.attachments.map(async (attachment) => ({
          filename: attachment.filename,
          mimeType: attachment.mimeType,
          contentBase64: await blobToBase64(attachment.content),
        })),
      )
    : undefined

  const body: SendMessageRequest = {
    from: message.from,
    to: message.to,
    cc: message.cc,
    bcc: message.bcc,
    subject: message.subject,
    textBody: message.textBody,
    htmlBody: message.htmlBody,
    attachments,
  }

  const response = await fetch(`${baseUrl}/api/v1/accounts/${encodeURIComponent(accountId)}/messages`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
  })
  if (!response.ok) {
    await throwApiError(response)
  }
  return (await response.json()) as SendMessageResponse
}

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
