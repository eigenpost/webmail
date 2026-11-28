// Message lists, conversations, search, flags, moves and bulk actions.
import type {
  BulkActionRequest,
  BulkActionResponse,
  BulkActionResultItem,
  ConversationListResponse,
  ConversationResponse,
  CopyMessageResponse,
  DeleteAllResponse,
  MarkAllReadResponse,
  MessageListResponse,
  MovedUids,
  MoveMessageResult,
  SearchParams,
  SearchResponse,
} from '@/lib/api-types'
import { DEFAULT_BASE_URL, ApiError, authorizedFetch, throwApiError } from './core'
import { folderUrl } from './folders'
import { readRequest, type ReadRequestOptions } from './parts'

/** The action named a UID under a folder numbering that has since changed: nothing was
 * done, and the folder must be reloaded. */
export function isUidValidityChanged(err: unknown): boolean {
  return err instanceof ApiError && err.code === 'uid_validity_changed'
}

/** The same, for one target of a bulk response, whose `error` starts with the code. */
export function isUidValidityChangedResult(result: BulkActionResultItem): boolean {
  return result.error !== null && result.error.startsWith('uid_validity_changed')
}

/** `body` with `uidValidity` added when it is known. */
function withUidValidity<T extends object>(body: T, uidValidity: number | undefined): T & { uidValidity?: number } {
  return uidValidity === undefined ? body : { ...body, uidValidity }
}

function messageActionUrl(accountId: string, folder: string, uid: number, action: string, baseUrl: string): string {
  return `${baseUrl}/api/v1/accounts/${encodeURIComponent(accountId)}/folders/${encodeURIComponent(folder)}/messages/${uid}/${action}`
}

/**
 * PATCH /api/v1/accounts/{accountID}/folders/{folder}/messages/{uid}/flags
 *
 * Adds/removes IMAP flags on one message — the message-actions plan's mark
 * read/unread (`add: ["\\Seen"]` for read, `remove: ["\\Seen"]` for unread). Resolves
 * on `204 No Content`; throws `ApiError` otherwise (same taxonomy as `listMessages`).
 */
export async function setMessageFlags(
  accountId: string,
  folder: string,
  uid: number,
  add: string[],
  remove: string[],
  uidValidity?: number,
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<void> {
  const response = await authorizedFetch(
    messageActionUrl(accountId, folder, uid, 'flags', baseUrl),
    {
      method: 'PATCH',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(withUidValidity({ add, remove }, uidValidity)),
    },
    baseUrl,
  )
  if (!response.ok) {
    await throwApiError(response)
  }
}

/**
 * POST /api/v1/accounts/{accountID}/folders/{folder}/messages/{uid}/move
 *
 * Relocates one message to `destFolder` — the message-actions plan's archive/
 * delete-as-move-to-trash, where `destFolder` is a real folder name (typically one of
 * the `specialFolders` values from `listFolders`, not a symbolic role). Resolves with
 * `{ newUid }` on `200 OK`; throws `ApiError` otherwise (same taxonomy as
 * `listMessages`).
 *
 * IMPORTANT: IMAP UIDs are unique only within one mailbox — the moved message gets a
 * *new* UID in `destFolder`, unrelated to the `uid` passed in here. Any caller that
 * needs to act on the message again afterward (e.g. an "undo"/move-back affordance)
 * MUST use the returned `newUid`, never the original `uid` — that would either 404 or,
 * worse, silently address a *different* message that now happens to hold that UID
 * number in `destFolder`. `newUid` is `null` when the server doesn't support UIDPLUS
 * (rare) and so never told us the new UID; there is then no reliable way to reference
 * this message by UID in `destFolder` afterward.
 */
export async function moveMessage(
  accountId: string,
  folder: string,
  uid: number,
  destFolder: string,
  uidValidity?: number,
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<MoveMessageResult> {
  const response = await authorizedFetch(
    messageActionUrl(accountId, folder, uid, 'move', baseUrl),
    {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(withUidValidity({ destFolder }, uidValidity)),
    },
    baseUrl,
  )
  if (!response.ok) {
    await throwApiError(response)
  }
  return (await response.json()) as MoveMessageResult
}

/**
 * POST /api/v1/accounts/{accountID}/folders/{folder}/messages/{uid}/copy
 *
 * Copies one message into `destFolder`, leaving the original in `folder` untouched
 * (mirrors `moveMessage` exactly except the source message is never removed). Resolves with `{ newUid }` on `200 OK` — the copy's UID in
 * `destFolder`, `null` when the server doesn't support UIDPLUS and so never told us
 * the new UID (same "caller must not guess" contract as `moveMessage`'s
 * `MoveMessageResult`). Throws `ApiError` otherwise (same taxonomy as `listMessages`).
 */
export async function copyMessage(
  accountId: string,
  folder: string,
  uid: number,
  destFolder: string,
  uidValidity?: number,
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<CopyMessageResponse> {
  const response = await authorizedFetch(
    messageActionUrl(accountId, folder, uid, 'copy', baseUrl),
    {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(withUidValidity({ destFolder }, uidValidity)),
    },
    baseUrl,
  )
  if (!response.ok) {
    await throwApiError(response)
  }
  return (await response.json()) as CopyMessageResponse
}

/**
 * POST /api/v1/accounts/{accountID}/trash/messages/{uid}/permanent-delete
 *
 * Permanently removes one message that already lives in Trash — deliberately not
 * nested under `.../folders/{folder}/...` (no `folder` parameter): the underlying
 * `Engine` method always targets the account's resolved Trash folder, so `{uid}` is
 * the message's UID *within Trash*. Callers (`message-view.tsx`) MUST only ever offer
 * this while the currently-open folder resolves to `specialFolders.trash` —
 * this function itself performs no such check. Resolves on `204 No Content`. Throws
 * `ApiError` with code `unsupported_extension` if Trash can't be resolved for this
 * account.
 *
 * `uidValidity` is Trash's; when given it is sent as `{uidValidity}`, otherwise the
 * request has no body (the server takes both).
 */
export async function permanentlyDeleteMessage(
  accountId: string,
  uid: number,
  uidValidity?: number,
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<void> {
  const response = await authorizedFetch(
    `${baseUrl}/api/v1/accounts/${encodeURIComponent(accountId)}/trash/messages/${uid}/permanent-delete`,
    uidValidity === undefined
      ? { method: 'POST' }
      : { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ uidValidity }) },
    baseUrl,
  )
  if (!response.ok) {
    await throwApiError(response)
  }
}

/**
 * POST /api/v1/accounts/{accountID}/folders/{folder}/delete-all
 *
 * Deletes every message below `uidNext` in `folder`: permanently in Trash and Spam (or
 * when there is no Trash), else by moving them to Trash. `uidValidity` and `uidNext` are
 * the folder's from the folder list, so mail arriving meanwhile is left alone. Throws
 * `ApiError` otherwise; 409 `uid_validity_changed` when the folder's numbering changed.
 */
export async function deleteAll(
  accountId: string,
  folder: string,
  snapshot: { uidValidity: number; uidNext: number },
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<DeleteAllResponse> {
  const response = await authorizedFetch(
    `${folderUrl(accountId, folder, baseUrl)}/delete-all`,
    {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ uidValidity: snapshot.uidValidity, uidNext: snapshot.uidNext }),
    },
    baseUrl,
  )
  if (!response.ok) {
    await throwApiError(response)
  }
  return (await response.json()) as DeleteAllResponse
}

/**
 * POST /api/v1/accounts/{accountID}/folders/{folder}/move-uids
 *
 * Undo of Delete all: moves `moved`'s messages back to `destFolder` in one command.
 * Throws `ApiError` otherwise; 409 `uid_validity_changed` when `moved.folder`'s numbering
 * changed.
 */
export async function moveUids(
  accountId: string,
  moved: MovedUids,
  destFolder: string,
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<void> {
  const response = await authorizedFetch(
    `${folderUrl(accountId, moved.folder, baseUrl)}/move-uids`,
    {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ uidValidity: moved.uidValidity, uids: moved.uids, destFolder }),
    },
    baseUrl,
  )
  if (!response.ok) {
    await throwApiError(response)
  }
}

/**
 * POST /api/v1/accounts/{accountID}/special-folders/{role}
 *
 * The folder for `role`, made first when the account has none, so Archive, Delete and
 * Report spam work on any account. Resolves with its name.
 */
export async function ensureSpecialFolder(
  accountId: string,
  role: 'archive' | 'trash' | 'junk',
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<string> {
  const response = await authorizedFetch(
    `${baseUrl}/api/v1/accounts/${encodeURIComponent(accountId)}/special-folders/${role}`,
    { method: 'POST' },
    baseUrl,
  )
  if (!response.ok) {
    await throwApiError(response)
  }
  return ((await response.json()) as { name: string }).name
}

/**
 * POST /api/v1/accounts/{accountID}/folders/{folder}/mark-all-read
 *
 * Marks read every unread message below `uidNext`, so mail arriving meanwhile stays
 * unread. The reply's `uids` are what Undo marks unread again; absent when nothing was
 * marked or the ranges were too many to send back. 409 `uid_validity_changed` when the
 * folder's numbering changed.
 */
export async function markAllRead(
  accountId: string,
  folder: string,
  snapshot: { uidValidity: number; uidNext: number },
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<MarkAllReadResponse> {
  const response = await authorizedFetch(
    `${folderUrl(accountId, folder, baseUrl)}/mark-all-read`,
    {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ uidValidity: snapshot.uidValidity, uidNext: snapshot.uidNext }),
    },
    baseUrl,
  )
  if (!response.ok) {
    await throwApiError(response)
  }
  return (await response.json()) as MarkAllReadResponse
}

/**
 * POST /api/v1/accounts/{accountID}/folders/{folder}/flags-uids
 *
 * Undo of Mark all as read: one flag change on `uids` (`[first, last]` ranges) of
 * `folder`. UIDs no longer there are skipped.
 */
export async function setFlagsUids(
  accountId: string,
  folder: string,
  change: { uidValidity: number; uids: [number, number][]; add: string[]; remove: string[] },
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<void> {
  const response = await authorizedFetch(
    `${folderUrl(accountId, folder, baseUrl)}/flags-uids`,
    {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(change),
    },
    baseUrl,
  )
  if (!response.ok) {
    await throwApiError(response)
  }
}

/**
 * GET /api/v1/accounts/{accountID}/folders/{folder}/messages?limit=&before=&beforeDate=
 *
 * `before`/`beforeDate` together form the keyset-pagination cursor
 * (docs/api/messages.md#list-messages): the list is sorted by `envelope.date`, not `uid`, so
 * continuing pagination requires both — `before` alone is not a valid cursor for
 * this endpoint (see message-list.tsx's `handleLoadMore`, which sources both from
 * the last loaded message rather than just its `uid`).
 */
export async function listMessages(
  accountId: string,
  folder: string,
  window: { limit?: number; before?: number; beforeDate?: string; deferPreviews?: boolean } & ReadRequestOptions,
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<MessageListResponse> {
  const params = new URLSearchParams()
  if (window.limit !== undefined) {
    params.set('limit', String(window.limit))
  }
  if (window.before !== undefined) {
    params.set('before', String(window.before))
  }
  if (window.beforeDate !== undefined) {
    params.set('beforeDate', window.beforeDate)
  }
  if (window.deferPreviews) {
    params.set('previews', 'deferred')
  }
  const query = params.toString()
  const url = `${baseUrl}/api/v1/accounts/${encodeURIComponent(accountId)}/folders/${encodeURIComponent(folder)}/messages${query ? `?${query}` : ''}`

  const response = await readRequest(url, window, baseUrl)
  if (!response.ok) {
    await throwApiError(response)
  }
  return (await response.json()) as MessageListResponse
}

/** GET .../folders/{folder}/conversations: conversation rows, newest first.
 * With `deferPreviews` each row's `latest` comes with `previewPending` and no snippet, for
 * `fetchPreviews` to fill in. */
export async function listConversations(
  accountId: string,
  folder: string,
  window: { limit?: number; before?: string; deferPreviews?: boolean } & ReadRequestOptions = {},
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<ConversationListResponse> {
  const params = new URLSearchParams()
  if (window.limit !== undefined) params.set('limit', String(window.limit))
  if (window.before !== undefined) params.set('before', window.before)
  if (window.deferPreviews) params.set('previews', 'deferred')
  const query = params.toString()
  const url = `${baseUrl}/api/v1/accounts/${encodeURIComponent(accountId)}/folders/${encodeURIComponent(folder)}/conversations${query ? `?${query}` : ''}`
  const response = await readRequest(url, window, baseUrl)
  if (!response.ok) {
    await throwApiError(response)
  }
  return (await response.json()) as ConversationListResponse
}

/** GET .../folders/{folder}/messages/{uid}/conversation: its members, oldest first. */
export async function fetchConversation(
  accountId: string,
  folder: string,
  uid: number,
  uidValidity?: number,
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<ConversationResponse> {
  const query = uidValidity === undefined ? '' : `?v=${uidValidity}`
  const url = `${baseUrl}/api/v1/accounts/${encodeURIComponent(accountId)}/folders/${encodeURIComponent(folder)}/messages/${uid}/conversation${query}`
  const response = await authorizedFetch(url, {}, baseUrl)
  if (!response.ok) {
    await throwApiError(response)
  }
  return (await response.json()) as ConversationResponse
}

/** The most UIDs one `listMessagesByUid` call may ask for. */
export const LIST_BY_UID_MAX = 100

/**
 * GET /api/v1/accounts/{accountID}/folders/{folder}/messages?uids=
 *
 * The listed messages with these UIDs, in list order; UIDs that no longer exist are
 * absent. Takes 1 to `LIST_BY_UID_MAX` UIDs and throws an `Error` otherwise, without
 * sending a request. `signal` aborts the request.
 */
export async function listMessagesByUid(
  accountId: string,
  folder: string,
  uids: number[],
  options: { deferPreviews?: boolean } = {},
  baseUrl: string = DEFAULT_BASE_URL,
  signal?: AbortSignal,
): Promise<MessageListResponse> {
  if (uids.length === 0 || uids.length > LIST_BY_UID_MAX) {
    throw new Error(`listMessagesByUid takes 1 to ${LIST_BY_UID_MAX} UIDs, got ${uids.length}`)
  }
  if (!uids.every((uid) => Number.isSafeInteger(uid) && uid > 0)) {
    throw new Error('listMessagesByUid takes positive integer UIDs')
  }
  let query = `uids=${uids.join(',')}`
  if (options.deferPreviews) {
    query += '&previews=deferred'
  }
  const url = `${baseUrl}/api/v1/accounts/${encodeURIComponent(accountId)}/folders/${encodeURIComponent(folder)}/messages?${query}`

  const response = await authorizedFetch(url, signal ? { signal } : {}, baseUrl)
  if (!response.ok) {
    await throwApiError(response)
  }
  return (await response.json()) as MessageListResponse
}

/**
 * POST /api/v1/accounts/{accountID}/folders/{folder}/previews
 *
 * The preview text of up to 100 messages, keyed by UID: the second half of a
 * `listMessages` call made with `deferPreviews`. UIDs that
 * no longer exist are absent from the result.
 */
export async function fetchPreviews(
  accountId: string,
  folder: string,
  uids: number[],
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<Record<number, string>> {
  const response = await authorizedFetch(
    `${baseUrl}/api/v1/accounts/${encodeURIComponent(accountId)}/folders/${encodeURIComponent(folder)}/previews`,
    {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ uids }),
    },
    baseUrl,
  )
  if (!response.ok) {
    await throwApiError(response)
  }
  const body = (await response.json()) as { previews: Record<string, string> }
  const out: Record<number, string> = {}
  for (const [uid, snippet] of Object.entries(body.previews)) {
    out[Number(uid)] = snippet
  }
  return out
}

/**
 * GET /api/v1/accounts/{accountID}/search?q=&scope=&folder=&limit=&before= plus the filters
 * (`unread`, `flagged`, `attachments`, `from`, `to`, `since`, `until`, `larger`).
 *
 * Backed by the backend's `Engine.Search`. `params.q` is sent when
 * non-empty; callers must give words, a filter or both (`useMessageSearch` enforces that,
 * mirroring the backend's `400 bad_request` with neither). Every other parameter is sent only when
 * set. Resolves with the parsed `SearchResponse` on `200 OK` — `results: []` is a valid "no matches"
 * response, not an error, and `skipped` lists filters the server refused. Throws `ApiError`
 * otherwise (same taxonomy as `listMessages`: `502 imap_unavailable`, `409 reauth_required`,
 * `404 unsupported_extension`).
 */
export async function searchMessages(
  accountId: string,
  params: SearchParams,
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<SearchResponse> {
  const query = new URLSearchParams()
  if (params.q !== '') query.set('q', params.q)
  const filters = params.filters
  if (filters) {
    if (filters.unread) query.set('unread', '1')
    if (filters.flagged) query.set('flagged', '1')
    if (filters.attachments) query.set('attachments', '1')
    if (filters.from) query.set('from', filters.from)
    if (filters.to) query.set('to', filters.to)
    if (filters.since) query.set('since', filters.since)
    if (filters.until) query.set('until', filters.until)
    if (filters.largerMb) query.set('larger', String(filters.largerMb))
  }
  if (params.scope !== undefined) {
    query.set('scope', params.scope)
  }
  if (params.folder !== undefined) {
    query.set('folder', params.folder)
  }
  if (params.limit !== undefined) {
    query.set('limit', String(params.limit))
  }
  if (params.before !== undefined) {
    query.set('before', String(params.before))
  }
  const response = await authorizedFetch(
    `${baseUrl}/api/v1/accounts/${encodeURIComponent(accountId)}/search?${query.toString()}`,
    {},
    baseUrl,
  )
  if (!response.ok) {
    await throwApiError(response)
  }
  return (await response.json()) as SearchResponse
}

/**
 * The backend's own per-request bulk-action cap, mirrored exactly (above it the server
 * answers `400 batch_too_large`). Callers of `bulkMessageAction` below MUST check
 * `request.targets.length` against this constant BEFORE calling it, so the person is told
 * before anything is sent — `bulkMessageAction` itself performs no such check, it only sends the
 * request. Kept here (not re-derived from a server response) since there is no
 * discovery endpoint for it.
 */
export const BULK_ACTION_MAX_TARGETS = 500

/**
 * POST /api/v1/accounts/{accountID}/messages/bulk
 *
 * Backed by the backend's `Engine.BulkSetFlags`/
 * `BulkMove`/`BulkDelete`. A single account-level endpoint
 * (not nested under one folder) since `request.targets` may each live in a different
 * folder (e.g. all-folders search results). Resolves with `{ results }` on `200 OK`
 * even when every individual target's `error` is non-null — callers MUST
 * inspect each `BulkActionResultItem.error`, never infer overall success from the HTTP
 * status alone. Throws `ApiError` otherwise, including `400 bad_request` with code
 * `batch_too_large` as a defense-in-depth fallback if a caller skips the
 * `BULK_ACTION_MAX_TARGETS` check above or the constant ever drifts from the backend's.
 * A target's `uidValidity` is sent when set and left out when undefined.
 */
export async function bulkMessageAction(
  accountId: string,
  request: BulkActionRequest,
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<BulkActionResponse> {
  const response = await authorizedFetch(
    `${baseUrl}/api/v1/accounts/${encodeURIComponent(accountId)}/messages/bulk`,
    {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(request),
    },
    baseUrl,
  )
  if (!response.ok) {
    await throwApiError(response)
  }
  return (await response.json()) as BulkActionResponse
}
