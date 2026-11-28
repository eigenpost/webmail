// Message structure, body parts and downloads.
import type { MessageStructure } from '@/lib/api-types'
import { DEFAULT_BASE_URL, authorizedFetch, backgroundFetch, throwApiError } from './core'

export function fetchBodyPartUrl(
  accountId: string,
  folder: string,
  uid: number,
  partPath: string,
  baseUrl: string = DEFAULT_BASE_URL,
): string {
  return messagePartUrl(accountId, folder, uid, partPath, undefined, baseUrl)
}

/** `messages/{uid}`'s URL under `folder`. */
function messageUrl(accountId: string, folder: string, uid: number, baseUrl: string): string {
  return `${baseUrl}/api/v1/accounts/${encodeURIComponent(accountId)}/folders/${encodeURIComponent(folder)}/messages/${uid}`
}

/** `?uidValidity=` when known, else nothing. */
function uidValidityQuery(uidValidity: number | undefined): string {
  return uidValidity === undefined ? '' : `?uidValidity=${uidValidity}`
}

/**
 * GET .../messages/{uid}/parts/{path}?uidValidity= — one part with its transfer
 * encoding removed; `''` or `'-'` is the whole message. Fetch it with `fetchMessagePart` or
 * `downloadAuthorizedFile`, never a bare link (it needs the bearer token).
 */
export function messagePartUrl(
  accountId: string,
  folder: string,
  uid: number,
  partPath: string,
  uidValidity?: number,
  baseUrl: string = DEFAULT_BASE_URL,
): string {
  const resolvedPartPath = partPath === '' ? '-' : partPath
  return `${messageUrl(accountId, folder, uid, baseUrl)}/parts/${resolvedPartPath}${uidValidityQuery(uidValidity)}`
}

/** How a message's structure or part is asked for; `background`: fetching ahead. */
export interface ReadRequestOptions {
  signal?: AbortSignal
  background?: boolean
}

export function readRequest(url: string, { signal, background }: ReadRequestOptions, baseUrl: string): Promise<Response> {
  return background ? backgroundFetch(url, { signal, priority: 'low' }, baseUrl) : authorizedFetch(url, { signal }, baseUrl)
}

/**
 * GET .../messages/{uid}/structure?uidValidity= — headers and the MIME tree, never
 * the content. Never sets `\Seen`. 409
 * `uid_validity_changed` when `uidValidity` no longer matches.
 */
export async function fetchStructure(
  accountId: string,
  folder: string,
  uid: number,
  uidValidity?: number,
  options: ReadRequestOptions = {},
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<MessageStructure> {
  const url = `${messageUrl(accountId, folder, uid, baseUrl)}/structure${uidValidityQuery(uidValidity)}`
  const response = await readRequest(url, options, baseUrl)
  if (!response.ok) {
    await throwApiError(response)
  }
  return (await response.json()) as MessageStructure
}

/** A fetched part: its decoded bytes and the `Content-Type` it was served with. */
export interface FetchedPart {
  bytes: Uint8Array<ArrayBuffer>
  contentType: string
}

/** Fetches one part's bytes (see `messagePartUrl`). */
export async function fetchMessagePart(
  accountId: string,
  folder: string,
  uid: number,
  partPath: string,
  uidValidity?: number,
  options: ReadRequestOptions = {},
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<FetchedPart> {
  const url = messagePartUrl(accountId, folder, uid, partPath, uidValidity, baseUrl)
  const response = await readRequest(url, options, baseUrl)
  if (!response.ok) {
    await throwApiError(response)
  }
  const bytes = new Uint8Array(await response.arrayBuffer())
  return { bytes, contentType: response.headers.get('Content-Type') ?? '' }
}

/** How long a download's `blob:` URL stays valid after the click. */
const DOWNLOAD_URL_LIFETIME_MS = 60_000

/**
 * Downloads a bearer-token-protected resource (a message body part, or the
 * whole-message case of it) by fetching it through `authorizedFetch` and triggering a
 * browser save via a same-origin `blob:` URL.
 *
 * A plain `<a href={fetchBodyPartUrl(...)} download>` — which this file's
 * `fetchBodyPartUrl` was, until this was found, assumed to support unmodified — does
 * NOT work: a browser's own navigation/download click never attaches a custom
 * `Authorization` header, and every resource endpoint behind `RequireAccessToken`
 * (backend `internal/api/auth_middleware.go`) accepts only that header, with no
 * session-cookie fallback. Every download in this app (attachments, whole-message
 * "Download as EML") MUST go through this function instead of a bare anchor `href`.
 */
export async function downloadAuthorizedFile(
  url: string,
  filename: string,
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<void> {
  const response = await authorizedFetch(url, {}, baseUrl)
  if (!response.ok) {
    await throwApiError(response)
  }
  const blob = await response.blob()
  const objectUrl = URL.createObjectURL(blob)
  try {
    const link = document.createElement('a')
    link.href = objectUrl
    link.download = filename
    document.body.appendChild(link)
    link.click()
    document.body.removeChild(link)
  } finally {
    // Firefox and Safari start the save after `click()` returns; revoking at once can
    // cancel it.
    setTimeout(() => URL.revokeObjectURL(objectUrl), DOWNLOAD_URL_LIFETIME_MS)
  }
}
