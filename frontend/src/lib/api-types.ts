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

/** The four documented `error` codes shared across all endpoints. */
export type ApiErrorCode =
  | 'imap_unavailable'
  | 'reauth_required'
  | 'unsupported_extension'
  | 'not_found'

export interface ApiErrorBody {
  error: ApiErrorCode
  message: string
}
