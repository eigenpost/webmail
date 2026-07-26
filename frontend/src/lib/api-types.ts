/**
 * Types mirroring the JSON shapes documented in
 * specs/002-existing-mailso-protocol-core/contracts/rest-api.md.
 * Do not add fields here that aren't in that contract.
 */

export interface Folder {
  name: string
  delimiter: string
  attributes: string[]
  uidValidity: number
  exists: number
  unseen: number
}

export interface Envelope {
  from: string[]
  to: string[]
  subject: string
  date: string
}

export interface MessageSummary {
  uid: number
  envelope: Envelope
  flags: string[]
  size: number
}

/** The documented `error` codes shared across all endpoints. */
export type ApiErrorCode =
  | 'imap_unavailable'
  | 'reauth_required'
  | 'unsupported_extension'
  | 'not_found'
  | 'send_rejected'
  | 'invalid_request'
  | 'sieve_not_configured'
  | 'script_rejected'

export interface ApiErrorBody {
  error: ApiErrorCode
  message: string
  /** Only present on a 422 `send_rejected` body — per-recipient rejection reasons. */
  rejected?: Record<string, string>
}

/** Mirrors `contracts/rest-api.md`'s send-endpoint amendment request shape. */
export interface SendMessageAttachment {
  filename: string
  mimeType: string
  contentBase64: string
}

export interface SendMessageRequest {
  from: string
  to?: string[]
  cc?: string[]
  bcc?: string[]
  subject: string
  textBody?: string
  htmlBody?: string | null
  attachments?: SendMessageAttachment[]
}

/** Mirrors `SendResult` — note `rejected` may be non-empty on a 200 (partial success). */
export interface SendMessageResponse {
  accepted: string[]
  rejected: Record<string, string>
  messageId: string
}

/** Mirrors `contracts/rest-api.md`'s Sieve Amendment `GET .../sieve/scripts` list entries. */
export interface ScriptSummary {
  name: string
  active: boolean
}

/** Mirrors `contracts/rest-api.md`'s Sieve Amendment `GET .../sieve/scripts/{name}` response. */
export interface SieveScript {
  name: string
  content: string
  active: boolean
}
