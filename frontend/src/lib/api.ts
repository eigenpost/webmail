/**
 * Typed fetch wrappers for the REST contract documented in
 * specs/002-existing-mailso-protocol-core/contracts/rest-api.md — that document is the
 * source of truth for every URL shape, JSON shape, and error taxonomy used here.
 *
 * Base URL defaults to `import.meta.env.VITE_API_BASE_URL` (see frontend/.env.development)
 * but can be overridden per-call, primarily for tests.
 */
import { getLanguage, t, type TranslationKey } from '@/i18n'
import { SOURCE_LANGUAGE } from '@/i18n/languages'
import { setSignedInBrand } from '@/lib/brand'
import { compareText } from '@/lib/locale-text'
import { beginAsking } from '@/lib/mail-cache/request-activity'
import { noteAnswer } from '@/lib/offline-session'
import type {
  AccountConfigRequest,
  AccountListItem,
  AutoReply,
  AutoReplyInput,
  CancelScheduledResponse,
  ConversationListResponse,
  ConversationResponse,
  AddAccountByEmailRequest,
  ApiErrorBody,
  ApiErrorCode,
  BulkActionRequest,
  BulkActionResponse,
  BulkActionResultItem,
  CopyMessageResponse,
  DeleteAllResponse,
  MarkAllReadResponse,
  MovedUids,
  Correspondent,
  Folder,
  FoldersResponse,
  LoginRequest,
  LoginResult,
  MessageListResponse,
  MessageOrigin,
  MessageRef,
  MessageStructure,
  MoveMessageResult,
  RecoveryActionRow,
  RecoveryCodesResponse,
  ScheduledList,
  ScheduledMessageResponse,
  ScriptSummary,
  SearchParams,
  SearchResponse,
  SendMessageRequest,
  SendMessageResponse,
  SavedDraftResponse,
  SessionResponse,
  SieveScript,
  FiltersResponse,
  Rule,
  Signature,
  PreferencesResponse,
  TrustedSender,
  Contact,
  ContactInput,
  ContactsSource,
  PushDevice,
  PushKey,
  TwoFactorEnrollResponse,
} from '@/lib/api-types'

export const DEFAULT_BASE_URL = import.meta.env.VITE_API_BASE_URL

/** Thrown by the wrappers below on any non-2xx response. */
export class ApiError extends Error {
  readonly status: number
  readonly code: ApiErrorCode | undefined
  /** Only set when the server returned a 422 `send_rejected` body's `rejected` map. */
  readonly rejected: Record<string, string> | undefined
  /** A 429's `Retry-After` in seconds, when the server sent one. */
  readonly retryAfterSeconds: number | undefined
  /** On `wrong_address`, where this mailbox signs in. */
  readonly signInAt: string | undefined

  constructor({
    status,
    code,
    message,
    rejected,
    retryAfterSeconds,
    signInAt,
  }: {
    status: number
    code: ApiErrorCode | undefined
    message: string
    rejected?: Record<string, string>
    retryAfterSeconds?: number
    signInAt?: string
  }) {
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.code = code
    this.rejected = rejected
    this.retryAfterSeconds = retryAfterSeconds
    this.signInAt = signInAt
  }
}

/**
 * In-memory access-token store (module-level, not React state — `api.ts` is a plain
 * module with no access to context). `session-context.tsx` calls `setAccessToken`
 * whenever it obtains a fresh token (initial bootstrap `getSession()`, `login`/
 * `login/2fa` completion) and `setAccessToken(null)` on logout/unauthenticated, so
 * this module-level value stays in sync with React's session state without either
 * side needing to import the other's internals.
 */
let currentAccessToken: string | null = null

export function setAccessToken(token: string | null): void {
  currentAccessToken = token
}

export function getAccessToken(): string | null {
  return currentAccessToken
}

/**
 * Injectable hooks letting `authorizedFetch`'s silent-refresh-on-401 logic (below)
 * reach back into `session-context.tsx`'s React state — mirroring the same
 * "plain module synced from React via an explicit setter" pattern as the token store
 * itself, rather than a generic pub/sub mechanism (this only ever has one subscriber:
 * the single `SessionProvider` mounted for the app). `session-context.tsx` calls
 * `setSessionRefreshHandlers` once on mount and `setSessionRefreshHandlers(null)` on
 * unmount.
 */
export interface SessionRefreshHandlers {
  /** Called with the fresh `SessionResponse` once a silent refresh succeeds, so
   * React state reflecting fields like `isAdministrator`/`twoFactorEnabled` (not just
   * the raw token, which this module already tracks itself) stays current too. */
  onRefreshed: (session: SessionResponse) => void
  /** Called when the silent refresh itself reveals the session is gone (the
   * refreshing `getSession()` call also 401s) — `session-context.tsx` uses this to
   * transition back to `unauthenticated`. */
  onExpired: () => void
}

let sessionRefreshHandlers: SessionRefreshHandlers | null = null

export function setSessionRefreshHandlers(handlers: SessionRefreshHandlers | null): void {
  sessionRefreshHandlers = handlers
}

function withAuthHeader(init: RequestInit): RequestInit {
  if (currentAccessToken === null) {
    return init
  }
  return {
    ...init,
    headers: {
      ...(init.headers as Record<string, string> | undefined),
      Authorization: `Bearer ${currentAccessToken}`,
    },
  }
}

/**
 * Shared low-level request helper for every bearer-token-protected resource endpoint
 * (folders/messages/sieve, accounts CRUD, 2FA management, admin) — attaches
 * `Authorization: Bearer <currentAccessToken>` (when present) and, on a `401`, gets a
 * fresh token through `refreshAccessToken` and retries the original request once. It
 * never loops or retries more than once per original call. `login`,
 * `completeTwoFactorLogin`, `logout`, and `getSession` do not go through this helper:
 * they predate having a token (or manage the cookie itself) and stay on plain `fetch`
 * with `credentials: 'include'`.
 *
 * On a `401`:
 * - if another caller already replaced the token this request used, the request is
 *   retried with the current token without a new refresh;
 * - if the session endpoint answers `401` (the session is gone), the original `401`
 *   response is returned and the session context has been told to sign out;
 * - any other refresh failure (network, 5xx) rejects with that error and keeps the
 *   user signed in, so the caller can retry.
 *
 * Only a `401` triggers the refresh. Any other status, including `409 reauth_required`
 * (the mail server rejected the account's stored credentials, not an Imapio session
 * problem), is returned to the caller untouched.
 *
 * Every final response is shown to the connection reporter (`setConnectionReporter`,
 * spec 013), which marks an account's mail server down or up from its mail routes,
 * and to the Imapio reporter (`setImapioReporter`) through `send`.
 *
 * `baseUrl` is only used for the internal refresh's `getSession()` call (so it hits
 * the same origin as `url` — mirroring every other wrapper's per-call `baseUrl`
 * override, primarily for tests); it defaults to `DEFAULT_BASE_URL` like every other
 * exported function in this module.
 */
export async function authorizedFetch(
  url: string,
  init: RequestInit = {},
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<Response> {
  // Fetching ahead gives way to this; the stream never ends, so it can't count.
  const finished = mailRouteAccount(url) !== null && !isEventsRoute(url) ? beginAsking() : null
  try {
    return await backgroundFetch(url, init, baseUrl)
  } finally {
    finished?.()
  }
}

/** `authorizedFetch` for a request nobody is waiting on, which nothing gives way to. */
async function backgroundFetch(url: string, init: RequestInit, baseUrl: string): Promise<Response> {
  const response = await fetchWithRefresh(url, init, baseUrl)
  noteAnswer()
  reportConnection(url, response)
  return response
}

async function fetchWithRefresh(url: string, init: RequestInit, baseUrl: string): Promise<Response> {
  const tokenUsed = currentAccessToken
  const response = await send(url, withAuthHeader(init))
  if (response.status !== 401) {
    return response
  }

  const tokenReplaced = currentAccessToken !== null && currentAccessToken !== tokenUsed
  if (!tokenReplaced && !(await refreshAccessToken(baseUrl))) {
    return response
  }
  return send(url, withAuthHeader(init))
}

/**
 * Whether Imapio itself answers (spec 013, research R4): `true` for down. The app's
 * `ConnectionProvider` registers one; `null` unregisters. The event stream reports
 * through `reportImapio` too.
 */
export type ImapioReporter = (down: boolean) => void

let imapioReporter: ImapioReporter | null = null

export function setImapioReporter(reporter: ImapioReporter | null): void {
  imapioReporter = reporter
}

export function reportImapio(down: boolean): void {
  imapioReporter?.(down)
}

/**
 * `fetch` for every request in this module. A network failure while the browser is
 * online reports Imapio down; a response reports it up, except a 5xx that isn't
 * Imapio's JSON error (a proxy's error page says nothing of Imapio).
 */
async function send(url: string, init: RequestInit): Promise<Response> {
  let response: Response
  try {
    response = await fetch(url, init)
  } catch (err) {
    if (err instanceof TypeError && navigator.onLine) reportImapio(true)
    throw err
  }
  if (response.status < 500 || (response.headers.get('Content-Type') ?? '').includes('application/json')) {
    reportImapio(false)
  }
  return response
}

/**
 * What a request said about an account's mail server (spec 013, research R4): a 502
 * `imap_unavailable` means it is not answering, any 2xx that it is, and a 409
 * `reauth_required` that it refused the stored password.
 */
export interface ConnectionReport {
  accountId: string
  kind: 'unavailable' | 'ok' | 'refused'
}

export type ConnectionReporter = (report: ConnectionReport) => void

/** The mailbox shown registers one (for its own account); `null` unregisters. */
let connectionReporter: ConnectionReporter | null = null

export function setConnectionReporter(reporter: ConnectionReporter | null): void {
  connectionReporter = reporter
}

/** IMAP-backed routes of one account. Sieve, credentials and account routes don't say
 * anything about the mail server. */
const MAIL_ROUTE = /\/api\/v1\/accounts\/([^/]+)\/(folders|search|messages|drafts|trash|events|correspondents)(\/|$)/

/** The account a mail route belongs to, or null for any other URL. */
function mailRouteAccount(url: string): string | null {
  const match = MAIL_ROUTE.exec(new URL(url, 'http://localhost').pathname)
  if (match === null) return null
  // `POST .../messages` itself is send: SMTP, not gated by the IMAP server (013 contract).
  if (match[2] === 'messages' && match[3] !== '/') return null
  try {
    return decodeURIComponent(match[1])
  } catch (err) {
    if (err instanceof URIError) return null
    throw err
  }
}

function isEventsRoute(url: string): boolean {
  return MAIL_ROUTE.exec(new URL(url, 'http://localhost').pathname)?.[2] === 'events'
}

function errorCodeOf(text: string): string | null {
  try {
    const parsed: unknown = JSON.parse(text)
    return isApiErrorBody(parsed) ? parsed.error : null
  } catch (err) {
    if (err instanceof SyntaxError) return null
    throw err
  }
}

/** Tells the reporter what `response` said about the mail server. A 502's or 409's code
 * is read from a clone, so the caller still gets the whole body. */
function reportConnection(url: string, response: Response): void {
  if (connectionReporter === null || !(response.ok || response.status === 502 || response.status === 409)) return
  const accountId = mailRouteAccount(url)
  if (accountId === null) return
  if (response.ok) {
    // A stream starting says nothing about the mail server: it sends `server` itself.
    if (!isEventsRoute(url)) connectionReporter({ accountId, kind: 'ok' })
    return
  }
  if (response.bodyUsed) return
  response
    .clone()
    .text()
    .then((text) => {
      const code = errorCodeOf(text)
      if (response.status === 502 && code === 'imap_unavailable') connectionReporter?.({ accountId, kind: 'unavailable' })
      if (response.status === 409 && code === 'reauth_required') connectionReporter?.({ accountId, kind: 'refused' })
    })
    .catch((err: unknown) => {
      // The caller gave up on the request; it no longer matters.
      if (err instanceof DOMException && err.name === 'AbortError') return
      console.warn('Reading an error response failed', err)
    })
}

/** The refresh in progress, shared by every caller that needs one (single-flight). */
let refreshInFlight: Promise<boolean> | null = null

/**
 * Gets a fresh access token through the cookie-authenticated `getSession()` and
 * updates the token store and the session context. Concurrent callers share one
 * request. Resolves `true` on success; resolves `false` only when the session endpoint
 * answers `401` (after telling the session context the session is gone); rejects with
 * the underlying error on any other failure, leaving the session in place. Used by
 * `authorizedFetch`'s retry-on-401 and by the live-events stream when the server
 * reports its token expired.
 */
export function refreshAccessToken(baseUrl: string = DEFAULT_BASE_URL): Promise<boolean> {
  if (refreshInFlight === null) {
    refreshInFlight = runRefresh(baseUrl).finally(() => {
      refreshInFlight = null
    })
  }
  return refreshInFlight
}

async function runRefresh(baseUrl: string): Promise<boolean> {
  let refreshed: SessionResponse
  try {
    refreshed = await getSession(baseUrl)
  } catch (err) {
    if (err instanceof ApiError && err.status === 401) {
      sessionRefreshHandlers?.onExpired()
      return false
    }
    throw err
  }
  setAccessToken(refreshed.accessToken)
  sessionRefreshHandlers?.onRefreshed(refreshed)
  return true
}

function isApiErrorBody(value: unknown): value is ApiErrorBody {
  return (
    typeof value === 'object' &&
    value !== null &&
    'error' in value &&
    typeof (value as { error: unknown }).error === 'string'
  )
}

/** `Retry-After` as delta-seconds (the only form the backend sends); `undefined` otherwise. */
function retryAfterSeconds(response: Response): number | undefined {
  const value = response.headers.get('Retry-After')
  if (value === null || !/^\d+$/.test(value.trim())) return undefined
  return Number(value.trim())
}

/**
 * The codes whose server message is always the same, so the phrase can stand in for it. A code whose
 * message varies by case (a reason, a limit, a field) has no phrase and keeps the server's own words.
 */
const ERROR_PHRASES: ReadonlyMap<string, TranslationKey> = new Map<string, TranslationKey>([
  ['account_not_allowed', 'notices.errors.account_not_allowed'],
  ['address_taken', 'notices.errors.address_taken'],
  ['conflict', 'notices.errors.conflict'],
  ['contacts_unavailable', 'notices.errors.contacts_unavailable'],
  ['discovery_failed', 'notices.errors.discovery_failed'],
  ['domain_not_allowed', 'notices.errors.domain_not_allowed'],
  ['draft_gone', 'notices.errors.draft_gone'],
  ['filter_action_unavailable', 'notices.errors.filter_action_unavailable'],
  ['invalid_address', 'notices.errors.invalid_address'],
  ['invalid_password', 'notices.errors.invalid_password'],
  ['link_invalid', 'notices.errors.link_invalid'],
  ['no_junk_folder', 'notices.errors.no_junk_folder'],
  ['no_recovery_address', 'notices.errors.no_recovery_address'],
  ['password_needed', 'notices.errors.password_needed'],
  ['protected_folder', 'notices.errors.protected_folder'],
  ['reauth_required', 'notices.errors.reauth_required'],
  ['reset_unavailable', 'notices.errors.reset_unavailable'],
  ['schedule_busy', 'notices.errors.schedule_busy'],
  ['send_rejected', 'notices.errors.send_rejected'],
  ['sieve_not_configured', 'notices.errors.sieve_not_configured'],
  ['smtp_not_configured', 'notices.errors.smtp_not_configured'],
  ['too_large', 'notices.errors.too_large'],
  ['too_many_attempts', 'notices.errors.too_many_attempts'],
  ['too_many_signatures', 'notices.errors.too_many_signatures'],
  ['two_factor_required', 'notices.errors.two_factor_required'],
  ['uid_validity_changed', 'notices.errors.uid_validity_changed'],
  ['verification_required', 'notices.errors.verification_required'],
  ['wrong_address', 'notices.errors.wrong_address'],
])

function requestFailed(status: number): string {
  return t('notices.errors.requestFailed', { status })
}

/**
 * The text a failed response shows: the code's phrase in the active language, else the server's
 * message, else the generic one. In English the server's message already is the phrase, so it is
 * used as sent.
 */
function errorText(code: string, message: string | undefined, status: number): string {
  const phrase = ERROR_PHRASES.get(code)
  if (phrase !== undefined && getLanguage() !== SOURCE_LANGUAGE) return t(phrase)
  return message ?? requestFailed(status)
}

export async function throwApiError(response: Response): Promise<never> {
  const retryAfter = response.status === 429 ? retryAfterSeconds(response) : undefined
  let parsed: unknown
  try {
    parsed = await response.json()
  } catch {
    throw new ApiError({
      status: response.status,
      code: undefined,
      message: requestFailed(response.status),
      retryAfterSeconds: retryAfter,
    })
  }

  if (isApiErrorBody(parsed)) {
    throw new ApiError({
      status: response.status,
      code: parsed.error,
      message: errorText(parsed.error, parsed.message, response.status),
      rejected: parsed.rejected,
      retryAfterSeconds: retryAfter,
      signInAt: parsed.signInAt,
    })
  }

  throw new ApiError({
    status: response.status,
    code: undefined,
    message: requestFailed(response.status),
    retryAfterSeconds: retryAfter,
  })
}

/**
 * GET /api/v1/accounts/{accountID}/folders
 *
 * Returns the full `FoldersResponse` (folders + `specialFolders`) rather than just the
 * `folders` array — `specialFolders` (message-actions plan) is computed server-side on
 * this same live call, so callers (`use-folders.ts`) get both without an extra round
 * trip and without re-deriving the SPECIAL-USE-or-name-fallback resolution client-side.
 */
export async function listFolders(
  accountId: string,
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<FoldersResponse> {
  const response = await authorizedFetch(
    `${baseUrl}/api/v1/accounts/${encodeURIComponent(accountId)}/folders`,
    {},
    baseUrl,
  )
  if (!response.ok) {
    await throwApiError(response)
  }
  return (await response.json()) as FoldersResponse
}

function foldersBaseUrl(accountId: string, baseUrl: string): string {
  return `${baseUrl}/api/v1/accounts/${encodeURIComponent(accountId)}/folders`
}

function folderUrl(accountId: string, folder: string, baseUrl: string): string {
  return `${foldersBaseUrl(accountId, baseUrl)}/${encodeURIComponent(folder)}`
}

/**
 * POST /api/v1/accounts/{accountID}/folders
 *
 * Creates a new folder — `parent: ''` creates a top-level folder, a non-empty `parent`
 * nests under an existing one (`specs/005-search-and-folder-management/contracts/
 * search-folder-api.md`). Resolves with the created `Folder` (same shape `listFolders`
 * returns per-item) on `201 Created`. Throws `ApiError` with code `bad_request`
 * (empty/oversized name) or `conflict` (server-rejected name, e.g. already exists) —
 * `err.message` carries the server's own explanation verbatim.
 */
export async function createFolder(
  accountId: string,
  parent: string,
  name: string,
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<Folder> {
  const response = await authorizedFetch(
    foldersBaseUrl(accountId, baseUrl),
    {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ parent, name }),
    },
    baseUrl,
  )
  if (!response.ok) {
    await throwApiError(response)
  }
  return (await response.json()) as Folder
}

/**
 * PATCH /api/v1/accounts/{accountID}/folders/{folder}
 *
 * Renames `folder` to `newName`. Resolves on `204 No Content` — callers refetch
 * `useFolders` to see the change rather than this function returning an updated
 * `Folder` itself. Throws `ApiError` with code `protected_folder` (system/special-use
 * folder — FR-010) or `conflict` (server-rejected new name); `err.message` carries the
 * server's own explanation verbatim.
 */
export async function renameFolder(
  accountId: string,
  folder: string,
  newName: string,
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<void> {
  const response = await authorizedFetch(
    folderUrl(accountId, folder, baseUrl),
    {
      method: 'PATCH',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ newName }),
    },
    baseUrl,
  )
  if (!response.ok) {
    await throwApiError(response)
  }
}

/**
 * DELETE /api/v1/accounts/{accountID}/folders/{folder}
 *
 * Deletes `folder`. Resolves on `204 No Content`. Throws `ApiError` with code
 * `protected_folder` the same way `renameFolder` does. The caller (`folder-list.tsx`)
 * is responsible for the confirmation step BEFORE calling this — this
 * function itself performs no confirmation of its own.
 */
export async function deleteFolder(
  accountId: string,
  folder: string,
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<void> {
  const response = await authorizedFetch(folderUrl(accountId, folder, baseUrl), { method: 'DELETE' }, baseUrl)
  if (!response.ok) {
    await throwApiError(response)
  }
}

/**
 * POST /api/v1/accounts/{accountID}/folders/{folder}/subscribe
 *
 * Subscribes `folder` — no request body. Resolves on `204 No Content`. Callers
 * refetch `useFolders` afterward to see the updated `"\Subscribed"` attribute rather
 * than this function returning an updated `Folder` itself.
 */
export async function subscribeFolder(
  accountId: string,
  folder: string,
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<void> {
  const response = await authorizedFetch(
    `${folderUrl(accountId, folder, baseUrl)}/subscribe`,
    { method: 'POST' },
    baseUrl,
  )
  if (!response.ok) {
    await throwApiError(response)
  }
}

/**
 * POST /api/v1/accounts/{accountID}/folders/{folder}/unsubscribe
 *
 * Unsubscribes `folder` — no request body. Resolves on `204 No Content`. Same
 * refetch-to-observe contract as `subscribeFolder`.
 */
export async function unsubscribeFolder(
  accountId: string,
  folder: string,
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<void> {
  const response = await authorizedFetch(
    `${folderUrl(accountId, folder, baseUrl)}/unsubscribe`,
    { method: 'POST' },
    baseUrl,
  )
  if (!response.ok) {
    await throwApiError(response)
  }
}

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
 * (User Story 4, `specs/006-search-and-folder-management-frontend`'s
 * contracts/frontend-api.md — mirrors `moveMessage` exactly except the source message
 * is never removed). Resolves with `{ newUid }` on `200 OK` — the copy's UID in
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
 * request has no body (both allowed, specs/012).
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
 * POST /api/v1/accounts/{accountID}/folders/{folder}/delete-all (specs/023
 * contracts/essentials.md §3)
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
 * POST /api/v1/accounts/{accountID}/folders/{folder}/move-uids (specs/023
 * contracts/essentials.md §3)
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
 * (contracts/rest-api.md): the list is sorted by `envelope.date`, not `uid`, so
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
 * `fetchPreviews` to fill in (023). */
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
 * Backed by `specs/005-search-and-folder-management`'s `Engine.Search`. `params.q` is sent when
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
 * The backend's own per-request bulk-action cap (`specs/005-search-and-folder-
 * management`'s FR-018, mirrored exactly — see `search-folder-api.md`'s
 * `400 batch_too_large`). Callers of `bulkMessageAction` below MUST check
 * `request.targets.length` against this constant BEFORE calling it (research.md §5,
 * FR-019) — `bulkMessageAction` itself performs no such check, it only sends the
 * request. Kept here (not re-derived from a server response) since there is no
 * discovery endpoint for it.
 */
export const BULK_ACTION_MAX_TARGETS = 500

/**
 * POST /api/v1/accounts/{accountID}/messages/bulk
 *
 * Backed by `specs/005-search-and-folder-management`'s `Engine.BulkSetFlags`/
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

/** The JSON body `POST /messages` and `POST /drafts` share, attachments base64-encoded.
 * A draft carries no `origin` (specs/018: send only). */
async function composeRequestBody(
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
 * PUT /api/v1/accounts/{accountID}/drafts/{uid} (specs/009, 021)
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

/** Sends `init` as JSON to `path` and returns the reply's JSON, or throws `ApiError`. */
async function signatureRequest<T>(path: string, init: RequestInit, baseUrl: string): Promise<T> {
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

/** GET /api/v1/signatures: the person's signatures, oldest first. */
export async function listSignatures(baseUrl: string = DEFAULT_BASE_URL): Promise<Signature[]> {
  const reply = await signatureRequest<{ signatures: Signature[] }>('/api/v1/signatures', {}, baseUrl)
  return reply.signatures
}

/** POST /api/v1/signatures. Throws `ApiError` 400 (field `name`/`html`) or 409 `too_many_signatures`. */
export async function createSignature(
  signature: { name: string; html: string },
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<Signature> {
  return signatureRequest('/api/v1/signatures', { method: 'POST', body: JSON.stringify(signature) }, baseUrl)
}

/** PUT /api/v1/signatures/{id}. */
export async function updateSignature(
  id: string,
  signature: { name: string; html: string },
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<Signature> {
  return signatureRequest(
    `/api/v1/signatures/${encodeURIComponent(id)}`,
    { method: 'PUT', body: JSON.stringify(signature) },
    baseUrl,
  )
}

/** DELETE /api/v1/signatures/{id}; accounts using it fall back to none. */
export async function deleteSignature(id: string, baseUrl: string = DEFAULT_BASE_URL): Promise<void> {
  await signatureRequest(`/api/v1/signatures/${encodeURIComponent(id)}`, { method: 'DELETE' }, baseUrl)
}

/** PUT /api/v1/accounts/{accountID}/signature-defaults; `null` is none. */
export async function setSignatureDefaults(
  accountId: string,
  defaults: { newSignatureId: string | null; replySignatureId: string | null },
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<AccountListItem> {
  return signatureRequest(
    `/api/v1/accounts/${encodeURIComponent(accountId)}/signature-defaults`,
    { method: 'PUT', body: JSON.stringify(defaults) },
    baseUrl,
  )
}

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
 * encoding removed; `''` or `'-'` is the whole message (specs/017
 * contracts/message-parts.md). Fetch it with `fetchMessagePart` or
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

function readRequest(url: string, { signal, background }: ReadRequestOptions, baseUrl: string): Promise<Response> {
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
 * JSON-wrapped, per contracts/rest-api.md's Sieve Amendment. Resolves on `204 No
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

/**
 * GET /api/v1/auth/session
 *
 * Per `specs/004-account-management-frontend/contracts/frontend-api.md`'s Auth
 * section — `credentials: 'include'` sends the `HttpOnly` session cookie. Throws
 * `ApiError` with `status: 401` when unauthenticated; callers (`use-session.ts`) catch
 * this specifically to transition to `'unauthenticated'` rather than treating it as an
 * unexpected error.
 */
export async function getSession(baseUrl: string = DEFAULT_BASE_URL): Promise<SessionResponse> {
  const response = await send(`${baseUrl}/api/v1/auth/session`, {
    credentials: 'include',
  })
  if (!response.ok) {
    await throwApiError(response)
  }
  const session = (await response.json()) as SessionResponse
  setSignedInBrand(session.brand ?? null)
  return session
}

/**
 * POST /api/v1/auth/login
 *
 * Validates mailbox credentials live and, on success, sets the session cookie
 * (`credentials: 'include'` per contracts/frontend-api.md's Auth section). Resolves
 * with either `{status: 'ok', userId}` or `{status: 'two_factor_required',
 * pendingLoginToken}` — both are documented success outcomes, not thrown errors.
 * Throws `ApiError{status: 401, code: 'invalid_credentials'}`,
 * `ApiError{status: 429, code: 'too_many_attempts', retryAfterSeconds}` or
 * `ApiError{status: 502, code: 'imap_unavailable'}` per
 * specs/016-client-sign-in/contracts/client-sign-in.md.
 */
export async function login(req: LoginRequest, baseUrl: string = DEFAULT_BASE_URL): Promise<LoginResult> {
  const response = await send(`${baseUrl}/api/v1/auth/login`, {
    method: 'POST',
    credentials: 'include',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(req),
  })
  if (!response.ok) {
    await throwApiError(response)
  }
  return (await response.json()) as LoginResult
}

/**
 * POST /api/v1/auth/login/2fa
 *
 * Completes a login that returned `two_factor_required`. Sets the session cookie on
 * success. Throws `ApiError{status: 401, code: 'invalid_credentials'}` on an
 * invalid/expired `pendingLoginToken` or a wrong/missing code (same generic code as
 * the first step, per FR-015 applying to the second factor too).
 */
export async function completeTwoFactorLogin(
  req: { pendingLoginToken: string; code: string },
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<LoginResult> {
  const response = await send(`${baseUrl}/api/v1/auth/login/2fa`, {
    method: 'POST',
    credentials: 'include',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(req),
  })
  if (!response.ok) {
    await throwApiError(response)
  }
  return (await response.json()) as LoginResult
}

/**
 * POST /api/v1/auth/logout — 204 No Content, idempotent (succeeds even if already
 * logged out, per contracts/frontend-api.md's Auth section, so this never throws on
 * a repeat call as long as the server responds 2xx).
 */
export async function logout(baseUrl: string = DEFAULT_BASE_URL): Promise<void> {
  const response = await send(`${baseUrl}/api/v1/auth/logout`, {
    method: 'POST',
    credentials: 'include',
  })
  if (!response.ok) {
    await throwApiError(response)
  }
}

/**
 * GET /api/v1/accounts
 *
 * Lists the caller's own Mail Accounts, unwrapping the `{ accounts: [...] }` envelope
 * per contracts/frontend-api.md's Accounts section. Goes through `authorizedFetch` —
 * bearer-token-authenticated, per the access-token hardening amendment.
 */
export async function listAccounts(baseUrl: string = DEFAULT_BASE_URL): Promise<AccountListItem[]> {
  const response = await authorizedFetch(`${baseUrl}/api/v1/accounts`, {}, baseUrl)
  if (!response.ok) {
    await throwApiError(response)
  }
  const body = (await response.json()) as { accounts: AccountListItem[] }
  return body.accounts
}

/**
 * POST /api/v1/accounts
 *
 * Adds a new, non-primary Mail Account, validated live before being saved. Resolves
 * with the created `AccountListItem` on `201`. Throws
 * `ApiError{status: 422, code: 'invalid_account'}` when the connection details fail
 * live verification.
 */
export async function addAccount(
  cfg: AccountConfigRequest,
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<AccountListItem> {
  const response = await authorizedFetch(
    `${baseUrl}/api/v1/accounts`,
    {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(cfg),
    },
    baseUrl,
  )
  if (!response.ok) {
    await throwApiError(response)
  }
  return (await response.json()) as AccountListItem
}

/**
 * POST /api/v1/accounts with `{email, password}`: the backend finds the servers using
 * the add-account lists. Throws `ApiError` 403 `account_not_allowed`,
 * 422 `discovery_failed` (resend with `addAccount`'s full shape) or 422 `invalid_account`.
 */
export async function addAccountByEmail(
  request: AddAccountByEmailRequest,
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<AccountListItem> {
  const response = await authorizedFetch(
    `${baseUrl}/api/v1/accounts`,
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
  return (await response.json()) as AccountListItem
}

/**
 * DELETE /api/v1/accounts/{accountID}
 *
 * Removes a non-primary account. Resolves on `204`. Throws
 * `ApiError{status: 400, code: 'primary_account_immutable'}` when `accountId` is the
 * caller's primary account, or `ApiError{status: 404, code: 'not_found'}` when it
 * doesn't exist or doesn't belong to the caller.
 */
export async function removeAccount(accountId: string, baseUrl: string = DEFAULT_BASE_URL): Promise<void> {
  const response = await authorizedFetch(
    `${baseUrl}/api/v1/accounts/${encodeURIComponent(accountId)}`,
    { method: 'DELETE' },
    baseUrl,
  )
  if (!response.ok) {
    await throwApiError(response)
  }
}

/**
 * PUT /api/v1/accounts/{accountID}/credentials
 *
 * Updates the stored connection secret(s) for an account (primary or additional),
 * re-validated live before being accepted. Resolves on `204`, resetting the
 * account's `credentialStatus` to `'ok'` server-side. Throws
 * `ApiError{status: 422, code: 'invalid_account'}` when the corrected details fail
 * live verification, or `ApiError{status: 404, code: 'not_found'}` when the account
 * doesn't exist or doesn't belong to the caller.
 */
export async function updateAccountCredentials(
  accountId: string,
  cfg: AccountConfigRequest,
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<void> {
  const response = await authorizedFetch(
    `${baseUrl}/api/v1/accounts/${encodeURIComponent(accountId)}/credentials`,
    {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(cfg),
    },
    baseUrl,
  )
  if (!response.ok) {
    await throwApiError(response)
  }
}

/**
 * PUT /api/v1/accounts/{accountID}/password
 *
 * Stores a new mail password for an account whose password changed at the mail server,
 * after the server has logged in with it. Resolves on `204` (the account is `ok` again).
 * Throws `ApiError` 422 `invalid_credentials` when the mail server refuses it, 502
 * `imap_unavailable` when it can't be reached, 429 `too_many_attempts` after too many
 * refused tries, 400 `invalid_request` for an empty one and 404 `not_found` for someone
 * else's account.
 */
export async function updateAccountPassword(
  accountId: string,
  password: string,
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<void> {
  const response = await authorizedFetch(
    `${baseUrl}/api/v1/accounts/${encodeURIComponent(accountId)}/password`,
    {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ password }),
    },
    baseUrl,
  )
  if (!response.ok) {
    await throwApiError(response)
  }
}

/**
 * POST /api/v1/auth/2fa/enroll
 *
 * Starts 2FA enrollment — resolves with the `otpauth://` `provisioningUri`
 * to be rendered client-side as a QR code. Goes through
 * `authorizedFetch` — bearer-token-authenticated, per the access-token hardening
 * amendment. Needs the mail password, so a stolen session can't turn it on.
 */
export async function enrollTwoFactor(
  grant: string,
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<TwoFactorEnrollResponse> {
  const response = await authorizedFetch(
    `${baseUrl}/api/v1/auth/2fa/enroll`,
    {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ grant }),
    },
    baseUrl,
  )
  if (!response.ok) {
    await throwApiError(response)
  }
  return (await response.json()) as TwoFactorEnrollResponse
}

/**
 * POST /api/v1/auth/2fa/verify
 *
 * Confirms enrollment with a real code from the authenticator app; activates 2FA and
 * resolves with the one-time-displayed recovery codes. Throws
 * `ApiError{status: 422, code: 'invalid_code'}` on a wrong code.
 */
export async function verifyTwoFactor(
  code: string,
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<RecoveryCodesResponse> {
  const response = await authorizedFetch(
    `${baseUrl}/api/v1/auth/2fa/verify`,
    {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ code }),
    },
    baseUrl,
  )
  if (!response.ok) {
    await throwApiError(response)
  }
  return (await response.json()) as RecoveryCodesResponse
}

export type VerifyAction = 'change_password' | 'change_recovery' | 'two_factor_on' | 'two_factor_manage'
export type VerifyMethod = 'password' | 'email' | 'authenticator'
export interface VerifyOptions {
  methods: VerifyMethod[]
  recoveryAddress: string | null
}

/** GET /api/v1/auth/verify: how this person can verify this action. */
export async function getVerifyOptions(action: VerifyAction, baseUrl: string = DEFAULT_BASE_URL): Promise<VerifyOptions> {
  const response = await authorizedFetch(`${baseUrl}/api/v1/auth/verify?action=${action}`, { method: 'GET' }, baseUrl)
  if (!response.ok) {
    await throwApiError(response)
  }
  return (await response.json()) as VerifyOptions
}

/** POST /api/v1/auth/verify/email: mails a code to the confirmed recovery address. */
export async function sendVerificationCode(baseUrl: string = DEFAULT_BASE_URL): Promise<void> {
  const response = await authorizedFetch(`${baseUrl}/api/v1/auth/verify/email`, { method: 'POST' }, baseUrl)
  if (!response.ok) {
    await throwApiError(response)
  }
}

/** POST /api/v1/auth/verify: resolves with a grant for this one action. */
export async function verifyAction(
  action: VerifyAction,
  method: VerifyMethod,
  secret: string,
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<string> {
  const response = await authorizedFetch(
    `${baseUrl}/api/v1/auth/verify`,
    { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ action, method, secret }) },
    baseUrl,
  )
  if (!response.ok) {
    await throwApiError(response)
  }
  return ((await response.json()) as { grant: string }).grant
}

/** GET /api/v1/auth/options: what the sign-in screen offers. */
export async function getAuthOptions(baseUrl: string = DEFAULT_BASE_URL): Promise<{ forgotPassword: boolean }> {
  const response = await send(`${baseUrl}/api/v1/auth/options`, { method: 'GET' })
  if (!response.ok) {
    await throwApiError(response)
  }
  return (await response.json()) as { forgotPassword: boolean }
}

async function postAuth(path: string, body: unknown, baseUrl: string): Promise<void> {
  const response = await send(`${baseUrl}${path}`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
  })
  if (!response.ok) {
    await throwApiError(response)
  }
}

/** POST /api/v1/auth/password/forgot: answers the same for every address. */
export function requestPasswordReset(email: string, baseUrl: string = DEFAULT_BASE_URL): Promise<void> {
  return postAuth('/api/v1/auth/password/forgot', { email }, baseUrl)
}

/** POST /api/v1/auth/password/reset, from a reset link. `code` only once asked for. */
export function resetPassword(
  req: { token: string; newPassword: string; code?: string },
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<void> {
  return postAuth('/api/v1/auth/password/reset', req, baseUrl)
}

/** POST /api/v1/auth/recovery-address/confirm, from a confirmation link. */
export function confirmRecoveryAddress(token: string, baseUrl: string = DEFAULT_BASE_URL): Promise<void> {
  return postAuth('/api/v1/auth/recovery-address/confirm', { token }, baseUrl)
}

/** GET /api/v1/auth/recovery-address: confirmed and waiting, both masked. */
export async function getRecoveryAddress(
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<{ address: string | null; pending: string | null }> {
  const response = await authorizedFetch(`${baseUrl}/api/v1/auth/recovery-address`, { method: 'GET' }, baseUrl)
  if (!response.ok) {
    await throwApiError(response)
  }
  return (await response.json()) as { address: string | null; pending: string | null }
}

/** PUT /api/v1/auth/recovery-address: mails a confirmation link to the new address. */
export async function setRecoveryAddress(
  grant: string,
  address: string,
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<void> {
  const response = await authorizedFetch(
    `${baseUrl}/api/v1/auth/recovery-address`,
    { method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ grant, address }) },
    baseUrl,
  )
  if (!response.ok) {
    await throwApiError(response)
  }
}

/** POST /api/v1/auth/invitations/accept: creates the mailbox and signs in, as `login` does. */
export async function acceptInvitation(token: string, password: string, baseUrl: string = DEFAULT_BASE_URL): Promise<LoginResult> {
  const response = await send(`${baseUrl}/api/v1/auth/invitations/accept`, {
    method: 'POST',
    credentials: 'include',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ token, password }),
  })
  if (!response.ok) {
    await throwApiError(response)
  }
  return (await response.json()) as LoginResult
}

export interface Invitation {
  id: string
  address: string
  recoveryAddress: string
  createdAt: string
  expiresAt: string
  state: 'pending' | 'accepted' | 'expired'
}

async function adminCall(path: string, init: RequestInit, baseUrl: string): Promise<Response> {
  const response = await authorizedFetch(`${baseUrl}${path}`, init, baseUrl)
  if (!response.ok) {
    await throwApiError(response)
  }
  return response
}

export interface InvitationList {
  /** Newest first. */
  invitations: Invitation[]
  /** Sorted; the domains a new mailbox can be created in. Empty when invitations aren't set up. */
  domains: string[]
}

/** GET /api/v1/admin/invitations. */
export async function listInvitations(baseUrl: string = DEFAULT_BASE_URL): Promise<InvitationList> {
  const response = await adminCall('/api/v1/admin/invitations', { method: 'GET' }, baseUrl)
  const body = (await response.json()) as Partial<InvitationList>
  return { invitations: body.invitations ?? [], domains: body.domains ?? [] }
}

/** POST /api/v1/admin/invitations: mails the invitation to `recoveryAddress`. */
export async function createInvitation(address: string, recoveryAddress: string, baseUrl: string = DEFAULT_BASE_URL): Promise<Invitation> {
  const response = await adminCall(
    '/api/v1/admin/invitations',
    { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ address, recoveryAddress }) },
    baseUrl,
  )
  return (await response.json()) as Invitation
}

/** POST /api/v1/admin/invitations/{id}/resend: a new link; the old one stops working. */
export async function resendInvitation(id: string, baseUrl: string = DEFAULT_BASE_URL): Promise<void> {
  await adminCall(`/api/v1/admin/invitations/${encodeURIComponent(id)}/resend`, { method: 'POST' }, baseUrl)
}

/** DELETE /api/v1/admin/invitations/{id}. */
export async function cancelInvitation(id: string, baseUrl: string = DEFAULT_BASE_URL): Promise<void> {
  await adminCall(`/api/v1/admin/invitations/${encodeURIComponent(id)}`, { method: 'DELETE' }, baseUrl)
}

export interface PasswordStatus {
  supported: boolean
  /** The last change through Imapio; null when there's no record. */
  changedAt: string | null
}

/** GET /api/v1/auth/password: whether this mailbox's password can be changed here, and when it last was. */
export async function getPasswordStatus(baseUrl: string = DEFAULT_BASE_URL): Promise<PasswordStatus> {
  const response = await authorizedFetch(`${baseUrl}/api/v1/auth/password`, { method: 'GET' }, baseUrl)
  if (!response.ok) {
    await throwApiError(response)
  }
  return (await response.json()) as PasswordStatus
}

/** GET /api/v1/auth/password: whether this mailbox's server lets a password be changed here. */
export async function getPasswordChangeSupport(baseUrl: string = DEFAULT_BASE_URL): Promise<boolean> {
  const response = await authorizedFetch(`${baseUrl}/api/v1/auth/password`, { method: 'GET' }, baseUrl)
  if (!response.ok) {
    await throwApiError(response)
  }
  const { supported } = (await response.json()) as { supported: boolean }
  return supported
}

/**
 * POST /api/v1/auth/password
 *
 * Changes the signed-in mailbox's password. Resolves on `204`; other sessions have ended and this
 * one carries on.
 */
export async function changePassword(
  grant: string,
  newPassword: string,
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<void> {
  const response = await authorizedFetch(
    `${baseUrl}/api/v1/auth/password`,
    {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ grant, newPassword }),
    },
    baseUrl,
  )
  if (!response.ok) {
    await throwApiError(response)
  }
}

/**
 * POST /api/v1/auth/2fa/disable
 *
 * Disables 2FA for the caller's own account. Resolves on `204`. Needs an
 * authenticator or recovery code, so a stolen session can't remove it.
 */
export async function disableTwoFactor(grant: string, baseUrl: string = DEFAULT_BASE_URL): Promise<void> {
  const response = await authorizedFetch(
    `${baseUrl}/api/v1/auth/2fa/disable`,
    {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ grant }),
    },
    baseUrl,
  )
  if (!response.ok) {
    await throwApiError(response)
  }
}

/**
 * POST /api/v1/auth/2fa/recovery-codes/regenerate
 *
 * Replaces the caller's recovery codes, resolving with the new set —
 * displayed exactly once, same as `verifyTwoFactor`'s response. Needs an
 * authenticator or recovery code.
 */
export async function regenerateRecoveryCodes(
  grant: string,
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<RecoveryCodesResponse> {
  const response = await authorizedFetch(
    `${baseUrl}/api/v1/auth/2fa/recovery-codes/regenerate`,
    {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ grant }),
    },
    baseUrl,
  )
  if (!response.ok) {
    await throwApiError(response)
  }
  return (await response.json()) as RecoveryCodesResponse
}

/**
 * POST /api/v1/admin/users/{userID}/2fa/disable
 *
 * Administrator-only recovery action: disables `userId`'s
 * two-factor authentication. Resolves on `204`, recording a Recovery Action Record
 * server-side. Throws `ApiError{status: 403, code: 'administrator_required'}` for a
 * non-administrator caller, or `ApiError{status: 404, code: 'not_found'}` when
 * `userId` doesn't exist.
 */
export async function adminDisableTwoFactor(
  userId: string,
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<void> {
  const response = await authorizedFetch(
    `${baseUrl}/api/v1/admin/users/${encodeURIComponent(userId)}/2fa/disable`,
    { method: 'POST' },
    baseUrl,
  )
  if (!response.ok) {
    await throwApiError(response)
  }
}

/**
 * GET /api/v1/admin/recovery-actions
 *
 * Administrator-only audit trail listing, unwrapping the
 * `{ actions: [...] }` envelope. Throws `ApiError{status: 403, code:
 * 'administrator_required'}` for a non-administrator caller.
 */
export async function listRecoveryActions(
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<RecoveryActionRow[]> {
  const response = await authorizedFetch(`${baseUrl}/api/v1/admin/recovery-actions`, {}, baseUrl)
  if (!response.ok) {
    await throwApiError(response)
  }
  const body = (await response.json()) as { actions: RecoveryActionRow[] }
  return body.actions
}

/** `/api/v1/trusted-senders`, per signed-in user. */
function trustedSendersUrl(baseUrl: string): string {
  return `${baseUrl}/api/v1/trusted-senders`
}

/** GET /api/v1/trusted-senders, unwrapping `{senders: [...]}`. */
export async function listTrustedSenders(baseUrl: string = DEFAULT_BASE_URL): Promise<TrustedSender[]> {
  const response = await authorizedFetch(trustedSendersUrl(baseUrl), {}, baseUrl)
  if (!response.ok) {
    await throwApiError(response)
  }
  const body = (await response.json()) as { senders: TrustedSender[] }
  return body.senders
}

/** POST /api/v1/trusted-senders: idempotent, `204`. The address is sent lower-cased; an
 * invalid one is `ApiError` 400 `invalid_request`. */
export async function trustSender(address: string, baseUrl: string = DEFAULT_BASE_URL): Promise<void> {
  const response = await authorizedFetch(
    trustedSendersUrl(baseUrl),
    {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ address: address.toLowerCase() }),
    },
    baseUrl,
  )
  if (!response.ok) {
    await throwApiError(response)
  }
}

/** DELETE /api/v1/trusted-senders/{address}: `204`, also when it was not trusted. */
export async function untrustSender(address: string, baseUrl: string = DEFAULT_BASE_URL): Promise<void> {
  const response = await authorizedFetch(
    `${trustedSendersUrl(baseUrl)}/${encodeURIComponent(address)}`,
    { method: 'DELETE' },
    baseUrl,
  )
  if (!response.ok) {
    await throwApiError(response)
  }
}

/** `/api/v1/preferences`, per signed-in user. */
function preferencesUrl(baseUrl: string): string {
  return `${baseUrl}/api/v1/preferences`
}

/** GET /api/v1/preferences: the stored document, `{}` with `updatedAt: null` when none. */
export async function getPreferences(baseUrl: string = DEFAULT_BASE_URL): Promise<PreferencesResponse> {
  const response = await authorizedFetch(preferencesUrl(baseUrl), {}, baseUrl)
  if (!response.ok) {
    await throwApiError(response)
  }
  return (await response.json()) as PreferencesResponse
}

/** PATCH /api/v1/preferences: merges `patch` (`null` removes a field) and returns the
 * merged document. An invalid known field is `ApiError` 400 `invalid_request` naming it. */
export async function patchPreferences(
  patch: Record<string, unknown>,
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<PreferencesResponse> {
  const response = await authorizedFetch(
    preferencesUrl(baseUrl),
    {
      method: 'PATCH',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(patch),
    },
    baseUrl,
  )
  if (!response.ok) {
    await throwApiError(response)
  }
  return (await response.json()) as PreferencesResponse
}

/** GET /api/v1/contacts/source */
export async function getContactsSource(baseUrl: string = DEFAULT_BASE_URL): Promise<ContactsSource> {
  const response = await authorizedFetch(`${baseUrl}/api/v1/contacts/source`, {}, baseUrl)
  if (!response.ok) await throwApiError(response)
  return (await response.json()) as ContactsSource
}

/** GET /api/v1/contacts, all of them, sorted by name in the active language (the server's order
 * doesn't know it), then by first address. */
export async function listContacts(baseUrl: string = DEFAULT_BASE_URL): Promise<Contact[]> {
  const response = await authorizedFetch(`${baseUrl}/api/v1/contacts`, {}, baseUrl)
  if (!response.ok) await throwApiError(response)
  const { contacts } = (await response.json()) as { contacts: Contact[] }
  return contacts.toSorted(
    (a, b) => compareText(a.name, b.name) || compareText(a.addresses[0] ?? '', b.addresses[0] ?? ''),
  )
}

/** POST /api/v1/contacts; an address already saved is `ApiError` 409 `contact_exists`. */
export async function addContact(input: ContactInput, baseUrl: string = DEFAULT_BASE_URL): Promise<Contact> {
  const response = await authorizedFetch(
    `${baseUrl}/api/v1/contacts`,
    { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(input) },
    baseUrl,
  )
  if (!response.ok) await throwApiError(response)
  return (await response.json()) as Contact
}

/** PUT /api/v1/contacts/{id} */
export async function updateContact(id: string, input: ContactInput, baseUrl: string = DEFAULT_BASE_URL): Promise<Contact> {
  const response = await authorizedFetch(
    `${baseUrl}/api/v1/contacts/${encodeURIComponent(id)}`,
    { method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(input) },
    baseUrl,
  )
  if (!response.ok) await throwApiError(response)
  return (await response.json()) as Contact
}

/** DELETE /api/v1/contacts/{id} */
export async function deleteContact(id: string, baseUrl: string = DEFAULT_BASE_URL): Promise<void> {
  const response = await authorizedFetch(
    `${baseUrl}/api/v1/contacts/${encodeURIComponent(id)}`,
    { method: 'DELETE' },
    baseUrl,
  )
  if (!response.ok) await throwApiError(response)
}

/** POST /api/v1/contacts/import with a vCard file. */
export async function importContacts(file: Blob, baseUrl: string = DEFAULT_BASE_URL): Promise<{ added: number; skipped: number }> {
  const response = await authorizedFetch(
    `${baseUrl}/api/v1/contacts/import`,
    { method: 'POST', headers: { 'Content-Type': 'text/vcard' }, body: file },
    baseUrl,
  )
  if (!response.ok) await throwApiError(response)
  return (await response.json()) as { added: number; skipped: number }
}

/** GET /api/v1/contacts/export, as a file to save. */
export async function exportContacts(baseUrl: string = DEFAULT_BASE_URL): Promise<Blob> {
  const response = await authorizedFetch(`${baseUrl}/api/v1/contacts/export`, {}, baseUrl)
  if (!response.ok) await throwApiError(response)
  return response.blob()
}

/** GET /api/v1/push/key: the key browsers subscribe with, or `enabled: false` when push is off here. */
export async function getPushKey(baseUrl: string = DEFAULT_BASE_URL): Promise<PushKey> {
  const response = await authorizedFetch(`${baseUrl}/api/v1/push/key`, {}, baseUrl)
  if (!response.ok) await throwApiError(response)
  return (await response.json()) as PushKey
}

/** PUT /api/v1/push/devices: registers this browser's subscription with the current session. Throws
 * `ApiError` 400 `push_endpoint_refused` or `invalid_request`, or 409 `push_disabled`. */
export async function putPushDevice(device: PushDevice, baseUrl: string = DEFAULT_BASE_URL): Promise<void> {
  const response = await authorizedFetch(
    `${baseUrl}/api/v1/push/devices`,
    { method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(device) },
    baseUrl,
  )
  if (!response.ok) await throwApiError(response)
}

/** DELETE /api/v1/push/devices; an endpoint the server doesn't know is also a success. */
export async function deletePushDevice(endpoint: string, baseUrl: string = DEFAULT_BASE_URL): Promise<void> {
  const response = await authorizedFetch(
    `${baseUrl}/api/v1/push/devices`,
    { method: 'DELETE', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ endpoint }) },
    baseUrl,
  )
  if (!response.ok) await throwApiError(response)
}
