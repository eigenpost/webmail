// The shared request path: base URL, errors, the in-memory access token and its refresh, and the
// reporters that tell the app when Eigenpost or a mail server stops answering.
import { getLanguage, SOURCE_LANGUAGE, t, type TranslationKey } from '@eigenpost/i18n'
import type { ApiErrorBody, ApiErrorCode, CalendarEvent, MailServerPart, ProviderProblem, SessionResponse, SystemMailTestStage } from './types'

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
  /** On `provider_test_failed`, what the provider refused. */
  readonly problem: ProviderProblem | undefined
  /** On `invalid_request`, the field refused. */
  readonly field: string | undefined
  /** On `mail_server_unreachable`, which server didn't answer. */
  readonly which: MailServerPart | undefined
  /** On `system_mail_failed`, where the test of Eigenpost's sender stopped. */
  readonly stage: SystemMailTestStage | undefined
  /** On `external_account_off`, the external service turned off for adding (`google`, `yahoo`…). */
  readonly service: string | undefined
  /** On `event_changed`, the server's newer copy. */
  readonly event: CalendarEvent | undefined

  constructor({
    status,
    code,
    message,
    rejected,
    retryAfterSeconds,
    signInAt,
    problem,
    field,
    which,
    stage,
    service,
    event,
  }: {
    status: number
    code: ApiErrorCode | undefined
    message: string
    rejected?: Record<string, string>
    retryAfterSeconds?: number
    signInAt?: string
    problem?: ProviderProblem
    field?: string
    which?: MailServerPart
    stage?: SystemMailTestStage
    service?: string
    event?: CalendarEvent
  }) {
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.code = code
    this.rejected = rejected
    this.retryAfterSeconds = retryAfterSeconds
    this.signInAt = signInAt
    this.problem = problem
    this.field = field
    this.which = which
    this.stage = stage
    this.service = service
    this.event = event
  }
}

/**
 * What an app wants to hear about requests, set once at its start (`setRequestHooks`): the webmail
 * pauses its background fetching while a mail request someone is waiting on runs, notes each answer
 * for opening offline, and paints the signed-in person's brand from each session answer.
 */
export interface RequestHooks {
  /** A mail request someone waits on started; the answer is called once it has finished. */
  onMailRequest?: () => () => void
  /** Eigenpost answered a request. */
  onAnswer?: () => void
  /** A session answer arrived. */
  onSession?: (session: SessionResponse) => void
}

let requestHooks: RequestHooks = {}

export function setRequestHooks(hooks: RequestHooks): void {
  requestHooks = hooks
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
 * (the mail server rejected the account's stored credentials, not an Eigenpost session
 * problem), is returned to the caller untouched.
 *
 * Every final response is shown to the connection reporter (`setConnectionReporter`),
 * which marks an account's mail server down or up from its mail routes,
 * and to the Eigenpost reporter (`setEigenpostReporter`) through `send`.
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
  const finished = mailRouteAccount(url) !== null && !isEventsRoute(url) ? (requestHooks.onMailRequest?.() ?? null) : null
  try {
    return await backgroundFetch(url, init, baseUrl)
  } finally {
    finished?.()
  }
}

/** `authorizedFetch` for a request nobody is waiting on, which nothing gives way to. */
export async function backgroundFetch(url: string, init: RequestInit, baseUrl: string): Promise<Response> {
  const response = await fetchWithRefresh(url, init, baseUrl)
  requestHooks.onAnswer?.()
  reportConnection(url, response)
  reportSetupRequired(response)
  return response
}

/**
 * Told when a request answers `403 second_factor_setup_required`: the person signed in with the
 * password on a domain that requires a second factor and has none yet, so nothing but setting one up
 * works. The session registers one; `null` unregisters.
 */
let setupRequiredHandler: (() => void) | null = null

export function setSetupRequiredHandler(handler: (() => void) | null): void {
  setupRequiredHandler = handler
}

/** Reads a 403's code from a clone, so the caller still gets the whole body. */
function reportSetupRequired(response: Response): void {
  if (setupRequiredHandler === null || response.status !== 403 || response.bodyUsed) return
  response
    .clone()
    .text()
    .then((text) => {
      if (errorCodeOf(text) === 'second_factor_setup_required') setupRequiredHandler?.()
    })
    .catch((err: unknown) => {
      if (err instanceof DOMException && err.name === 'AbortError') return
      console.warn('Reading an error response failed', err)
    })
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
 * Whether Eigenpost itself answers: `true` for down. The app's
 * `ConnectionProvider` registers one; `null` unregisters. The event stream reports
 * through `reportEigenpost` too.
 */
export type EigenpostReporter = (down: boolean) => void

let eigenpostReporter: EigenpostReporter | null = null

export function setEigenpostReporter(reporter: EigenpostReporter | null): void {
  eigenpostReporter = reporter
}

export function reportEigenpost(down: boolean): void {
  eigenpostReporter?.(down)
}

/**
 * `fetch` for every request in this module. A network failure while the browser is
 * online reports Eigenpost down; a response reports it up, except a 5xx that isn't
 * Eigenpost's JSON error (a proxy's error page says nothing of Eigenpost).
 */
export async function send(url: string, init: RequestInit): Promise<Response> {
  let response: Response
  try {
    response = await fetch(url, init)
  } catch (err) {
    if (err instanceof TypeError && navigator.onLine) reportEigenpost(true)
    throw err
  }
  if (response.status < 500 || (response.headers.get('Content-Type') ?? '').includes('application/json')) {
    reportEigenpost(false)
  }
  return response
}

/**
 * What a request said about an account's mail server: a 502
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
  // `POST .../messages` itself is send: SMTP, not gated by the IMAP server.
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
  ['no_factor_here', 'notices.errors.no_factor_here'],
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
      problem: parsed.problem,
      field: typeof parsed.field === 'string' ? parsed.field : undefined,
      which: parsed.which === 'imap' || parsed.which === 'smtp' || parsed.which === 'sieve' ? parsed.which : undefined,
      stage: parsed.stage === 'connect' || parsed.stage === 'tls' || parsed.stage === 'auth' || parsed.stage === 'send' ? parsed.stage : undefined,
      service: typeof parsed.service === 'string' ? parsed.service : undefined,
      event: parsed.error === 'event_changed' && typeof parsed.event === 'object' && parsed.event !== null ? parsed.event : undefined,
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
 * GET /api/v1/auth/session
 *
 * `credentials: 'include'` sends the `HttpOnly` session cookie. Throws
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
  requestHooks.onSession?.(session)
  return session
}
