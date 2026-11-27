// Sending, drafts and address suggestions.
import type {
  Correspondent,
  MessageOrigin,
  MessageRef,
  SavedDraftResponse,
  SendMessageRequest,
  SendMessageResponse,
} from '@/lib/api-types'
import { DEFAULT_BASE_URL, authorizedFetch, throwApiError } from './core'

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
  attachments?: { filename: string; mimeType: string; content: Blob | File; contentId?: string }[]
  /** Part paths of the draft being replaced or sent to keep. */
  keepAttachments?: string[]
  /** Send only: the draft this send replaces, removed after delivery. */
  draftUid?: number
  inReplyTo?: string
  references?: string[]
  /** Send only; `saveDraft` leaves it out (drafts refuse it). */
  origin?: MessageOrigin
  attachOriginal?: MessageRef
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
  const response = await authorizedFetch(
    `${baseUrl}/api/v1/accounts/${encodeURIComponent(accountId)}/messages`,
    {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(await composeRequestBody(message)),
    },
    baseUrl,
  )
  if (!response.ok) {
    await throwApiError(response)
  }
  return (await response.json()) as SendMessageResponse
}

/** The JSON body `POST /messages` and `POST /drafts` share, attachments base64-encoded.
 * A draft carries no `origin`: only a send has one. */
export async function composeRequestBody(
  message: OutgoingComposeMessage,
  { draft = false }: { draft?: boolean } = {},
): Promise<SendMessageRequest> {
  const attachments = message.attachments
    ? await Promise.all(
        message.attachments.map(async (attachment) => ({
          filename: attachment.filename,
          mimeType: attachment.mimeType,
          contentBase64: await blobToBase64(attachment.content),
          ...(attachment.contentId ? { contentId: attachment.contentId } : {}),
        })),
      )
    : undefined

  return {
    from: message.from,
    to: message.to,
    cc: message.cc,
    bcc: message.bcc,
    subject: message.subject,
    textBody: message.textBody,
    htmlBody: message.htmlBody,
    attachments,
    inReplyTo: message.inReplyTo,
    references: message.references,
    origin: draft ? undefined : message.origin,
    attachOriginal: message.attachOriginal,
    keepAttachments: message.keepAttachments?.length ? message.keepAttachments : undefined,
    draftUid: draft ? undefined : message.draftUid,
  }
}

/**
 * POST /api/v1/accounts/{accountID}/drafts
 *
 * Saves a new draft to the account's Drafts folder; the body has the same shape as
 * `sendMessage`'s.
 */
export async function saveDraft(
  accountId: string,
  message: OutgoingComposeMessage,
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<SavedDraftResponse> {
  const response = await authorizedFetch(
    `${baseUrl}/api/v1/accounts/${encodeURIComponent(accountId)}/drafts`,
    {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(await composeRequestBody(message, { draft: true })),
    },
    baseUrl,
  )
  if (!response.ok) {
    await throwApiError(response)
  }
  return (await response.json()) as SavedDraftResponse
}

/**
 * PUT /api/v1/accounts/{accountID}/drafts/{uid}
 *
 * Replaces draft `uid` with a new version; `keepAttachments` names parts of `uid` to keep.
 * Throws `ApiError{status: 409, code: 'draft_gone'}` when `uid` no longer exists.
 */
export async function replaceDraft(
  accountId: string,
  uid: number,
  message: OutgoingComposeMessage,
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<SavedDraftResponse> {
  const response = await authorizedFetch(
    `${baseUrl}/api/v1/accounts/${encodeURIComponent(accountId)}/drafts/${uid}`,
    {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(await composeRequestBody(message, { draft: true })),
    },
    baseUrl,
  )
  if (!response.ok) {
    await throwApiError(response)
  }
  return (await response.json()) as SavedDraftResponse
}

/** DELETE /api/v1/accounts/{accountID}/drafts/{uid}: discards a draft. */
export async function deleteDraft(accountId: string, uid: number, baseUrl: string = DEFAULT_BASE_URL): Promise<void> {
  const response = await authorizedFetch(
    `${baseUrl}/api/v1/accounts/${encodeURIComponent(accountId)}/drafts/${uid}`,
    { method: 'DELETE' },
    baseUrl,
  )
  if (!response.ok) {
    await throwApiError(response)
  }
}

/** GET /api/v1/accounts/{accountID}/correspondents: people for address suggestions. */
export async function fetchCorrespondents(accountId: string, baseUrl: string = DEFAULT_BASE_URL): Promise<Correspondent[]> {
  const response = await authorizedFetch(
    `${baseUrl}/api/v1/accounts/${encodeURIComponent(accountId)}/correspondents`,
    {},
    baseUrl,
  )
  if (!response.ok) {
    await throwApiError(response)
  }
  return ((await response.json()) as { correspondents: Correspondent[] }).correspondents
}
