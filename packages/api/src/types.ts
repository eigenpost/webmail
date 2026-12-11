/**
 * Types mirroring the JSON shapes of the REST contract (rest-api.md and its amendments).
 * Do not add fields here that aren't in that contract.
 */

export interface Folder {
  name: string
  delimiter: string
  attributes: string[]
  uidValidity: number
  exists: number
  unseen: number
  /** The folder's UIDNEXT; 0 when the server didn't answer it. Bounds Delete all to what was there. */
  uidNext: number
  /** The server stores keywords on this folder's messages; Mute needs it. Absent from a
   * folder list cached before the server sent it. */
  keywords?: boolean
}

/**
 * Mirrors `GET .../folders`'s `specialFolders` field (message-actions plan) — the
 * real folder name to use as a move destination for "Trash"/"Archive", or `null` when
 * the server has neither a SPECIAL-USE nor name-fallback candidate for that role. The
 * frontend uses this to decide whether to show the Archive/Delete actions at all
 * (hide, not disable) rather than re-deriving the resolution logic client-side.
 */
export interface SpecialFolders {
  trash: string | null
  archive: string | null
  /** On the bundled mail server, the folder it sets refused mail aside in, treated like Spam;
   * `null` elsewhere. Absent from a folder list cached before the server sent it. */
  rejects?: string | null
  /** On the bundled mail server, the folders it files DMARC and TLS reports in: no unread count,
   * never notified, listed after the person's own folders. `[]` elsewhere; absent from a folder
   * list cached before the server sent it. */
  reports?: string[]
}

/** Mirrors `GET .../folders`'s full `200 OK` response shape. */
export interface FoldersResponse {
  folders: Folder[]
  specialFolders: SpecialFolders
  /** True when the server reported subscription state; when false, a missing
   * `\Subscribed` does not mean "not subscribed". */
  subscriptionKnown: boolean
}

/** One parsed From/To/Cc entry (`GET .../messages`'s envelope address shape). */
export interface EnvelopeAddress {
  name: string
  mailbox: string
  host: string
  email: string
}

export interface Envelope {
  from: EnvelopeAddress[]
  to: EnvelopeAddress[]
  cc?: EnvelopeAddress[]
  subject: string
  date: string
}

export interface MessageSummary {
  uid: number
  envelope: Envelope
  flags: string[]
  size: number
  /** Best-effort plain-text body preview (backend's `internal/imap/snippet.go`),
   * fetched via a small budget-bounded partial `BODY.PEEK[TEXT]` alongside the rest
   * of this summary — never a second request, never the full body. `''` is a normal
   * "no preview available" outcome (e.g. deeply nested MIME structure), not an
   * error — render it as an absent preview, not a failure state. */
  snippet: string
  /** Whether any MIME part in the message qualifies as an attachment — computed
   * server-side from BODYSTRUCTURE alongside the rest of this summary, never a
   * second request. Drives the row list's attachment indicator. */
  hasAttachments: boolean
  /** Set when the list was requested with `deferPreviews`: `snippet` is empty because
   * it has not been fetched yet (fill it in with `fetchPreviews`), not because the
   * message has no text. Absent otherwise. */
  previewPending?: boolean
  /** On a draft an assistant connection wrote: that connection. `null` or absent otherwise. */
  madeBy?: MadeBy | null
}

/** The assistant connection that wrote a draft. */
export interface MadeBy {
  connectionId: string
  name: string
}

/** Mirrors `PATCH .../messages/{uid}/flags`'s request body (message-actions plan). */
export interface SetFlagsRequest {
  add: string[]
  remove: string[]
  /** The folder's UIDVALIDITY when the UID was listed; a mismatch is a 409
   * `uid_validity_changed` and nothing changes. */
  uidValidity?: number
}

/**
 * Mirrors `POST .../messages/{uid}/move`'s `200 OK` response body (message-actions
 * plan). `newUid` is the moved message's UID in `destFolder` — IMAP UIDs are unique
 * only within one mailbox, so this is *not* the same as the UID passed in the
 * request path — or `null` when the server doesn't support UIDPLUS and so never told
 * us the new UID.
 */
export interface MoveMessageResult {
  newUid: number | null
  /** `destFolder`'s UIDVALIDITY, present when `newUid` is not null. */
  uidValidity?: number
}

/**
 * Mirrors the search contract's `GET .../search` query parameters. `folder` is required server-side when `scope` is
 * `'folder'` or omitted, ignored when `scope` is `'all_folders'`.
 */
export type SearchScope = 'folder' | 'all_folders'

/** Narrowing filters on a search, ANDed with each other and with the words. An absent field is off. */
export interface SearchFilters {
  unread?: boolean
  flagged?: boolean
  attachments?: boolean
  /** Sender text, 1–200 characters. */
  from?: string
  /** To or Cc text, 1–200 characters. */
  to?: string
  /** `YYYY-MM-DD`, inclusive. */
  since?: string
  /** `YYYY-MM-DD`, inclusive. */
  until?: string
  /** Whole MB, 1–1000. */
  largerMb?: number
}

export interface SearchParams {
  /** May be empty when `filters` has one on. */
  q: string
  scope?: SearchScope
  folder?: string
  limit?: number
  before?: number
  filters?: SearchFilters
}

/** One entry of `GET .../search`'s `results` array — `message` reuses the existing
 * `MessageSummary` shape unchanged, alongside the folder it was found in (always
 * meaningful, but only rendered in the UI when `scope: 'all_folders'`). */
export interface SearchResult {
  folder: string
  /** `folder`'s UIDVALIDITY. */
  uidValidity: number
  message: MessageSummary
}

/** `GET .../folders/{folder}/messages`'s `200 OK` body. */
export interface MessageListResponse {
  messages: MessageSummary[]
  uidValidity: number
}

/** Mirrors `GET .../search`'s full `200 OK` response shape. An empty `results: []` is
 * a valid response representing "no matches," not an error. */
export interface SearchResponse {
  results: SearchResult[]
  /** The filters' parameter names the server refused, which were dropped; present only then. */
  skipped?: string[]
}

/**
 * Mirrors the folder contract's `POST .../folders/{folder}/messages/{uid}/copy` `200 OK`
 * response body.
 * `newUid` is the copy's UID in the destination folder — the same nullable-when-no-
 * UIDPLUS contract as `MoveMessageResult`. Permanent-delete and empty-trash have no
 * response body of their own (`204 No Content`), so no type is needed for those.
 */
export interface CopyMessageResponse {
  newUid: number | null
  /** The destination's UIDVALIDITY, present when `newUid` is not null. */
  uidValidity?: number
}

/**
 * Mirrors the folder contract's `POST .../messages/bulk` request/response shapes
 * (docs/api/messages.md#bulk-actions). One entry of a `BulkActionRequest`'s `targets` array — a message address
 * spanning both `folder` and `uid` since bulk targets (especially from an all-folders
 * search) can live in different folders, unlike the single-message endpoints which take
 * `folder` as a separate path segment.
 */
export interface BulkTarget {
  folder: string
  uid: number
  /** `folder`'s UIDVALIDITY when the UID was listed; a mismatch fails this target with
   * an `error` starting `uid_validity_changed`. Omitted when unknown. */
  uidValidity?: number
}

/** Mirrors `POST .../messages/bulk`'s request body — a discriminated union on
 * `action`. `'delete'` moves each target to Trash (the existing move-to-Trash
 * semantics, resolved server-side); it is not the permanent-delete endpoint. */
export type BulkActionRequest =
  | { action: 'set_flags'; targets: BulkTarget[]; add: string[]; remove: string[] }
  | { action: 'move'; targets: BulkTarget[]; destFolder: string }
  | { action: 'delete'; targets: BulkTarget[] }
  /** Trash only: a target elsewhere fails with `not_in_trash`. No Undo. */
  | { action: 'permanent_delete'; targets: BulkTarget[] }
  /** Keywords where the server allows them, then a move to the junk-role folder
   * (`spam`) or INBOX (`not_spam`). */
  | { action: 'spam'; targets: BulkTarget[] }
  | { action: 'not_spam'; targets: BulkTarget[] }

/** One entry of `POST .../messages/bulk`'s `200 OK` `results` array — per-target
 * outcome, never inferred from the overall HTTP status (a `200 OK` is returned even
 * when every target's `error` is non-null). `newUid` is present for `action: 'move'`
 * and `action: 'delete'` results (delete is a move to Trash server-side, so the same
 * new-UID contract applies), mirroring `MoveMessageResult`'s nullable-when-no-UIDPLUS
 * contract — absent for `set_flags` results, which move nothing. */
export interface BulkActionResultItem {
  folder: string
  uid: number
  error: string | null
  newUid?: number | null
  /** The destination's UIDVALIDITY, next to a non-null `newUid`. */
  uidValidity?: number
  /** `spam`/`not_spam` only: whether this target moved, and where to. */
  ok?: boolean
  destFolder?: string
}

/** Mirrors `POST .../folders/{folder}/delete-all`'s `200 OK`. */
export interface DeleteAllResponse {
  count: number
  result: 'moved' | 'deleted'
  /** Where a move put the messages, as `[first, last]` UID ranges; absent when the server
   * reported no COPYUID. What Undo moves back. */
  moved?: MovedUids
}

/** Mirrors `POST .../folders/{folder}/mark-all-read`'s `200 OK`. */
export interface MarkAllReadResponse {
  count: number
  /** The UIDs marked read, as `[first, last]` ranges: what Undo marks unread again. */
  uids?: [number, number][]
}

/** A set of messages in `folder`. */
export interface MovedUids {
  folder: string
  uidValidity: number
  uids: [number, number][]
}

/** Mirrors `POST .../messages/bulk`'s full `200 OK` response shape. */
export interface BulkActionResponse {
  results: BulkActionResultItem[]
}

/** Mirrors the contract's error code table. */
export type ApiErrorCode =
  // Admin app addresses on the bundled mail server's web server
  | 'host_in_use'
  | 'webmail_site_missing'
  | 'web_server_refused'
  // Contacts
  | 'contact_exists'
  | 'contacts_unavailable'
  // Calendar
  | 'calendar_unavailable'
  | 'event_changed'
  | 'calendar_read_only'
  | 'last_calendar'
  | 'calendar_kept'
  | 'no_calendar_server'
  | 'invitation_outdated'
  | 'invalid_invitation'
  | 'calendar_managed_elsewhere'
  | 'not_a_google_account'
  | 'link_needs_password'
  | 'link_exists'
  | 'too_many_links'
  | 'calendar_server_not_found'
  | 'sign_in_failed'
  | 'subscription_exists'
  | 'too_many_subscriptions'
  | 'feed_unreachable'
  | 'not_a_calendar'
  | 'too_large'
  | 'too_many_events'
  // Mail, folder, send, draft and Sieve routes
  | 'bad_request'
  | 'invalid_request'
  | 'not_found'
  | 'draft_gone'
  | 'unsupported_extension'
  | 'conflict'
  | 'uid_validity_changed'
  | 'protected_folder'
  | 'reauth_required'
  | 'batch_too_large'
  | 'payload_too_large'
  | 'send_rejected'
  | 'script_rejected'
  | 'sieve_not_configured'
  | 'sieve_unsupported'
  | 'filter_action_unavailable'
  | 'smtp_not_configured'
  | 'imap_unavailable'
  | 'internal_error'
  | 'no_junk_folder'
  | 'needs_bundled_server'
  // Auth and account routes
  | 'invalid_credentials'
  | 'invalid_credential'
  | 'second_factor_setup_required'
  | 'managed_by_server'
  | 'last_factor'
  | 'no_passkey'
  | 'invalid_account'
  | 'invalid_code'
  | 'invalid_password'
  | 'password_rejected'
  | 'unsupported'
  | 'link_invalid'
  | 'two_factor_required'
  | 'reset_unavailable'
  | 'reset_needs_administrator'
  | 'invalid_address'
  | 'address_taken'
  | 'domain_not_allowed'
  | 'wrong_address'
  | 'no_factor_here'
  | 'verification_required'
  | 'password_needed'
  | 'no_recovery_address'
  | 'administrator_required'
  | 'unauthenticated'
  | 'primary_account_immutable'
  | 'too_many_attempts'
  | 'human_check_failed'
  | 'account_not_allowed'
  | 'external_account_off'
  | 'discovery_failed'
  | 'push_endpoint_refused'
  | 'push_disabled'
  | 'schedule_busy'
  // Provider sign-in (redirect codes and account routes)
  | 'cancelled'
  | 'scope_missing'
  | 'account_exists'
  | 'account_mismatch'
  | 'provider_unavailable'
  | 'expired'
  | 'provider_account'
  | 'no_password'
  // Assistant connections
  | 'assistants_off'
  | 'invalid_name'
  | 'invalid_permission'
  | 'invalid_accounts'
  | 'revoked'
  // Assistant sign-in consent
  | 'request_expired'
  // Administration of the bundled mail server
  | 'mail_server_unavailable'
  | 'exists'
  | 'domain_not_empty'
  | 'last_administrator'
  | 'no_mailbox_here'
  | 'spare_not_published'
  | 'signing_key'
  | 'confirm_mismatch'
  | 'provider_test_failed'
  | 'system_mailbox'
  | 'not_supported'
  // Setup in the browser
  | 'setup_code_invalid'
  | 'setup_done'
  | 'mail_server_unreachable'
  // Eigenpost's own sender
  | 'system_mail_failed'
  // Moving mailboxes in
  | 'import_running'
  | 'source_unreachable'
  | 'brand_name_taken'

export interface ApiErrorBody {
  error: ApiErrorCode
  message: string
  /** Only present on a 422 `send_rejected` body — per-recipient rejection reasons. */
  rejected?: Record<string, string>
  /** Only on `wrong_address`: where this mailbox signs in. */
  signInAt?: string
  /** Only on `provider_test_failed`: what the provider refused. */
  problem?: ProviderProblem
  /** On `invalid_request`: the field refused. */
  field?: string
  /** On `mail_server_unreachable`: which server didn't answer. */
  which?: MailServerPart
  /** On `system_mail_failed`: where the test of Eigenpost's sender stopped. */
  stage?: SystemMailTestStage
  /** On `external_account_off`: the external service turned off for adding. */
  service?: string
  /** On `event_changed`: the server's newer copy. */
  event?: CalendarEvent
}

/** Mirrors the send request shape (docs/api/compose-and-drafts.md#send). */
export interface SendMessageAttachment {
  filename: string
  mimeType: string
  contentBase64: string
  /** Makes it an inline part the HTML references as `cid:`. */
  contentId?: string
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
  /** UID of the draft this send replaces; removed from Drafts after a successful send. */
  draftUid?: number
  /** The original's Message-Id, for a reply or forward. */
  inReplyTo?: string
  /** The conversation chain: the original's References, then its Message-Id. */
  references?: string[]
  /** Send only: the message replied to or forwarded, marked after the send. */
  origin?: MessageOrigin
  /** Send and drafts: the original attached whole as `message/rfc822` (forward as attachment). */
  attachOriginal?: MessageRef
  /** PUT /drafts/{uid}, or send with `draftUid`: part paths of that draft to keep. */
  keepAttachments?: string[]
}

/** One message by its identity: its folder, UID and the folder's UIDVALIDITY. */
export interface MessageRef {
  folder: string
  uid: number
  uidValidity: number
}

/** `reply` marks the original `\Answered`, `forward` marks it `$Forwarded`. */
export type OriginAction = 'reply' | 'forward'

export interface MessageOrigin extends MessageRef {
  action: OriginAction
}

/** Mirrors `SendResult` — note `rejected` may be non-empty on a 200 (partial success). */
/** `POST /api/v1/accounts/{accountID}/drafts` 201. */
export interface SavedDraftResponse {
  uid: number
  folder: string
  /** PUT only: whether the replaced draft was removed. */
  previousRemoved?: boolean
  /** The saved draft's attachment and inline parts, for the next save's `keepAttachments`. */
  attachments: DraftAttachment[]
}

/** One attachment or inline part of a saved draft. */
export interface DraftAttachment {
  path: string
  filename: string
  mimeType: string
  size: number
  contentId: string | null
}

/** One person from the account's recent mail, for address suggestions. */
export interface Correspondent {
  name: string
  address: string
  sent: number
  received: number
}

export interface SendMessageResponse {
  accepted: string[]
  rejected: Record<string, string>
  messageId: string
  sentCopy: SentCopyOutcome
  /** Present only when `sentCopy` is `'failed'`. */
  sentCopyError?: string
  /** `null` when the request had no `draftUid`. */
  draftRemoved: boolean | null
  /** Present when the request had an `origin`: whether the server kept the mark. */
  originMarked?: boolean
}

/** The drafts contract's `sentCopy` values. */
export type SentCopyOutcome = 'saved' | 'server' | 'failed'

/** Mirrors the `GET .../sieve/scripts` list entries (docs/api/filters-and-auto-reply.md#list-scripts). */
export interface ScriptSummary {
  name: string
  active: boolean
  /** Eigenpost's own script, which holds its rules: shown as the rules, not as a script. */
  imapio?: boolean // Contract name, kept from before the rename.
}

/** Mirrors the `GET .../sieve/scripts/{name}` response (docs/api/filters-and-auto-reply.md#read-a-script). */
export interface SieveScript {
  name: string
  content: string
  active: boolean
}

/** What a filter condition looks at. `to_cc` is either of To and Cc; `list` is the List-Id. */
export type ConditionField = 'from' | 'to_cc' | 'subject' | 'list'
export type ConditionOp = 'contains' | 'not_contains' | 'is'

export interface Condition {
  field: ConditionField
  op: ConditionOp
  value: string
}

/** One thing a rule does. `folder` is the server's folder name. */
export type Action =
  | { type: 'move'; folder: string }
  | { type: 'read' }
  | { type: 'flag' }
  | { type: 'delete' }
  | { type: 'forward'; address: string }
  | { type: 'stop' }

export type ActionType = Action['type']

/** One filter rule, kept in the account's own filter script on the mail server. */
export interface Rule {
  id: string
  name: string
  on: boolean
  match: 'all' | 'any'
  conditions: Condition[]
  actions: Action[]
}

/** What the server's filter language offers beyond filing into a folder. */
export interface FilterExtensions {
  /** Moving into a folder that doesn't exist yet creates it. */
  mailbox: boolean
  /** Needed for mark as read and flag. */
  imap4flags: boolean
  /** A forward can keep the original without a second action. */
  copy: boolean
}

/** `GET`, `PUT` and `POST activate` on `.../filters`. */
export interface FiltersResponse {
  rules: Rule[]
  extensions: FilterExtensions
  /** Eigenpost's script is the active one. */
  active: boolean
  /** Another script is active instead, so Eigenpost's rules don't run. */
  otherActive: string | null
}

/**
 * The response shape of `GET /api/v1/auth/session`.
 */
export interface SessionResponse {
  userId: string
  isAdministrator: boolean
  twoFactorEnabled: boolean
  /** Short-lived (10-minute) signed bearer token, presented as `Authorization: Bearer
   * <accessToken>` on every resource endpoint (folders/messages/sieve, accounts CRUD,
   * 2FA management, admin) — see backend/internal/auth/access_token.go. Held only in
   * the client's (`@eigenpost/api`) in-memory token store, never persisted client-side. */
  accessToken: string
  /** RFC3339 timestamp of `accessToken`'s expiry. */
  accessTokenExpiresAt: string
  /** The primary account's domain's brand, `null` for none. */
  brand?: Brand | null
}

/**
 * The request shape of `POST /api/v1/auth/login`. `imapPassword` is
 * write-only: it is never echoed back in any response type, and it is held only in
 * transient component-local form state, never persisted client-side.
 */
/** Mirrors `POST /api/v1/auth/login`'s body. */
export interface LoginRequest {
  email: string
  password: string
  /** The Turnstile token; only when the sign-in options carry `turnstile`. */
  turnstileToken?: string
}

/**
 * Mirrors `POST /api/v1/auth/login` and `POST /api/v1/auth/login/2fa`'s `200 OK`
 * response shapes — a discriminated union on `status`.
 */
export type LoginResult =
  | {
      status: 'ok'
      userId: string
      accessToken: string
      accessTokenExpiresAt: string
      /** The mailbox's domain requires a second factor and it has none: only the factor routes answer until one is added. */
      setupRequired?: boolean
    }
  | {
      status: 'two_factor_required'
      pendingLoginToken: string
      /** What this person can use; absent from older answers, read as an authenticator code or a recovery code. */
      factors?: SecondFactorKind[]
      /** The WebAuthn request options when one of the factors is a passkey, else `null`. */
      passkey?: PasskeyRequestOptions | null
      /** The masked recovery address when an emailed code is offered, else `null`. */
      emailHint?: string | null
    }

/** A way to pass the second step of sign-in. */
export type SecondFactorKind = 'totp' | 'passkey' | 'email' | 'recovery'

/** WebAuthn request options as the mail server sends them, for `navigator.credentials.get`. */
export interface PasskeyRequestOptions {
  publicKey: PublicKeyCredentialRequestOptionsJSON
}

/** WebAuthn creation options as the mail server sends them, for `navigator.credentials.create`. */
export interface PasskeyCreationOptions {
  publicKey: PublicKeyCredentialCreationOptionsJSON
}

/** A passkey's answer, the `PublicKeyCredential` as JSON, posted back as it is. */
export type PasskeyCredential = RegistrationResponseJSON | AuthenticationResponseJSON

/** `POST /api/v1/auth/login/passkey/options`: what to ask the browser for, and the token to sign in with (5 minutes, once). */
export interface PasskeySignInStart {
  options: PasskeyRequestOptions
  passkeyToken: string
}

/** A factor kept by the bundled mail server. */
export type FactorType = 'totp' | 'passkey' | 'email'

/** One of a mailbox's second factors, as the person and an administrator see it. */
export interface Factor {
  id: string
  type: FactorType
  name: string
  createdAt: string
  /** `null` until first used. */
  lastUsedAt: string | null
}

/** `GET /api/v1/auth/factors`. */
export interface FactorList {
  factors: Factor[]
  recoveryCodesLeft: number
  /** The mailbox's domain requires a factor. */
  required: boolean
}

/** `POST /api/v1/auth/factors/totp`: the app's secret, to show once as a QR code and a key. */
export interface TotpFactorStart {
  enrollToken: string
  secret: string
  provisioningUri: string
}

/** `POST /api/v1/auth/factors/passkey`. */
export interface PasskeyFactorStart {
  enrollToken: string
  options: PasskeyCreationOptions
}

/** `POST /api/v1/auth/factors/email`: a code went to the confirmed recovery address, shown masked. */
export interface EmailFactorStart {
  enrollToken: string
  address: string
}

/** A factor just added; `recoveryCodes` only with the first one, shown once. */
export interface AddedFactor {
  factor: Factor
  recoveryCodes: string[] | null
}

/** A sign-in provider the operator can set up. */
export type SignInProvider = 'google' | 'microsoft'

/** `GET /api/v1/auth/providers/match`: who handles an address's mail, and whether it's set up here. */
export type ProviderMatch = { provider: SignInProvider; configured: boolean } | { provider: null; configured: false }

/** Why a provider sign-in flow starts: see `GET /api/v1/auth/providers/{provider}/start`. */
export type ProviderIntent = 'signin' | 'add' | 'reauth' | 'switch'

export type AccountSignIn = 'password' | SignInProvider

export interface AccountFeatures {
  filters: boolean
  autoReply: boolean
  /** `server`: the account's mail server doesn't offer what's off. Absent otherwise. */
  reason?: 'server'
}

/** `GET /api/v1/auth/options`: what the sign-in screen offers. */
export interface AuthOptions {
  forgotPassword: boolean
  /** The providers configured for this webmail host; empty when none. */
  providers: SignInProvider[]
  /** Those of `providers` that may sign in on this host. */
  signIn: SignInProvider[]
  /** Those of `providers` that may be added as another account. */
  addAccount: SignInProvider[]
  /** The human check's Cloudflare Turnstile site key; null when the check is off. */
  turnstile: { siteKey: string } | null
  /** The bundled server takes passkey sign-ins, without the password. */
  passkeys: boolean
}

/**
 * One entry of
 * `GET /api/v1/accounts`'s list (and `POST /api/v1/accounts`'s `201` response). Never
 * carries a secret field, per data-model.md's cross-entity invariant.
 */
export interface AccountListItem {
  id: string
  imapUsername: string
  /** The account's email address, omitted when unknown. */
  address?: string
  isPrimary: boolean
  credentialStatus: 'ok' | 'needs_update'
  /** How the account signs in to its mail server: a stored password or a provider's grant. */
  signIn?: AccountSignIn
  /** What the account's mail server lets Eigenpost manage; both false for provider accounts. */
  features?: AccountFeatures
  /** The account's default signature for new messages, `null` for none. */
  newSignatureId?: string | null
  /** The account's default signature for replies and forwards, `null` for none. */
  replySignatureId?: string | null
}

/** What an app password signs in to: IMAP, submission and ManageSieve; CalDAV; or both. */
export type AppPasswordScope = 'mail' | 'calendar' | 'both'

/** One of a mailbox's app passwords, without the password itself. */
export interface AppPassword {
  id: string
  /** 1–64 characters, unique per mailbox. */
  name: string
  scope: AppPasswordScope
  createdAt: string
  /** `null` until first used; updated at most once a minute. */
  lastUsedAt: string | null
  /** The client address of the last use, `""` until then. */
  lastAddress: string
}

/** `GET /api/v1/accounts/{accountID}/app-passwords`: `appPasswords` is false for a mailbox that can't have them. */
export interface AppPasswordList {
  appPasswords: boolean
  items: AppPassword[]
}

/** A mail server as a device types it in: `tls` true for TLS from the start, false for STARTTLS. */
export interface AppPasswordServer {
  host: string
  port: number
  tls: boolean
}

/** What to type into the device beside the app password. */
export interface AppPasswordSettings {
  imap: AppPasswordServer
  smtp: AppPasswordServer
  /** `null` when the server has no calendars. */
  caldav: { url: string } | null
  username: string
}

/** `POST /api/v1/accounts/{accountID}/app-passwords`: `password` (`epap_…`) is in this answer only, never again. */
export interface CreatedAppPassword extends AppPassword {
  password: string
  settings: AppPasswordSettings
}

/**
 * `POST /api/v1/accounts/{accountID}/app-passwords/apple-link`: a new app password inside a profile for an
 * iPhone, iPad or Mac, opened at `url` until `expiresAt`. The password itself is only in the profile.
 */
export interface AppleDeviceLink extends AppPassword {
  url: string
  expiresAt: string
  /** False when the mail server has no certificate for the mail host: the profile installs as Unverified. */
  signed: boolean
}

/** How strict the bundled mail server's junk filter is for one account. */
export type JunkFilter = 'off' | 'normal' | 'strict'

/** `GET`/`PUT /api/v1/accounts/{accountID}/junk`, on the bundled mail server only. */
export interface JunkSettings {
  filter: JunkFilter
  /** The server keeps a copy of the mail it refuses, in Rejects; off by default. */
  keepRefused: boolean
  /** Refused mail stays in Rejects instead of being removed after a while. Ignored, and read as
   * false, while `keepRefused` is off. */
  keepRejects: boolean
}

/** One entry of `GET /api/v1/auth/sign-ins`: a sign-in to this user, newest first. */
export interface MySignIn {
  at: string
  result: 'ok' | 'wrong_password' | 'two_factor_failed'
  clientAddress: string
  /** Browser and system ("Firefox on Linux"), `""` when unknown. */
  device: string
  /** The sign-in that started this session. */
  current: boolean
}

/**
 * One entry of `GET /api/v1/auth/sessions` (and the admin app's `users/{id}/sessions`): a session signed
 * in now, the current one first, then the most recently active.
 */
export interface MySession {
  /** Opaque and stable for the session's life; never the token. */
  id: string
  /** Browser and system ("Firefox on Linux"), `""` when unknown. */
  device: string
  /** The client's address at its last request. */
  lastAddress: string
  /** The last request, to the minute. */
  lastActiveAt: string
  createdAt: string
  /** This session; in the admin app, the administrator's own. */
  current: boolean
}

/** One of the person's named signatures.
 * Pictures are `data:` URLs inside `html`. */
export interface Signature {
  id: string
  name: string
  html: string
  updatedAt: string
}

/**
 * The request shape of `POST /api/v1/accounts`,
 * `DELETE /api/v1/accounts/{accountID}`'s counterpart add, and
 * `PUT /api/v1/accounts/{accountID}/credentials`. `secret` fields are write-only:
 * never echoed back in any response type, held only in transient component-local form
 * state, never persisted client-side.
 */
export interface AccountConfigRequest {
  imap: { host: string; port: number; tlsMode: string; username: string; secret: string }
  smtp?: { host: string; port: number; tlsMode: string; username: string; secret: string } | null
  sieve?: { host: string; port: number; tlsMode: string; username: string; secret: string } | null
}

/**
 * `POST /api/v1/accounts` by address:
 * the backend finds the servers. 403 `account_not_allowed`, 422 `discovery_failed`.
 */
export interface AddAccountByEmailRequest {
  email: string
  password: string
}

/**
 * The response shape of `POST /api/v1/auth/2fa/enroll`. The
 * `otpauth://` URI is rendered client-side into a QR code — never
 * sent anywhere but this app's own backend.
 */
export interface TwoFactorEnrollResponse {
  provisioningUri: string
}

/**
 * The response shape of both `POST /api/v1/auth/2fa/verify` and
 * `POST /api/v1/auth/2fa/recovery-codes/regenerate`. Recovery codes are displayed
 * exactly once — never persisted client-side.
 */
export interface RecoveryCodesResponse {
  recoveryCodes: string[]
}

/**
 * One entry of
 * `GET /api/v1/admin/recovery-actions`'s list. Read-only from the interface's
 * perspective — no edit/delete UI exists or is needed for this type.
 */
export interface RecoveryActionRow {
  id: string
  administratorUserId: string
  affectedUserId: string
  action: string
  createdAt: string
}

/** Decoded (RFC 2047) headers of `GET .../messages/{uid}/structure`; absent headers are
 * omitted. */
export interface MessageStructureHeaders {
  from?: string
  to?: string
  cc?: string
  subject?: string
  date?: string
  messageId?: string
  inReplyTo?: string
  references?: string
  replyTo?: string
  /** Only on stored copies (drafts, Sent): a reopened draft keeps its Bcc. */
  bcc?: string
}

/** `text`/`html`: the body to show; `inline`: an embedded image; `attachment`: the rest. */
export type MessagePartRole = 'text' | 'html' | 'inline' | 'attachment'

/** One leaf part of a message's MIME tree (containers are not listed). */
export interface MessagePart {
  /** IMAP section path ("1", "2.1"), used with `.../parts/{path}`. */
  path: string
  /** Lower-cased MIME type. */
  type: string
  charset?: string
  /** The encoded size the server reports (approximate for display). */
  size: number
  disposition?: 'inline' | 'attachment'
  filename?: string
  /** The Content-ID without angle brackets. */
  contentId?: string
  role: MessagePartRole
}

/** `GET .../messages/{uid}/structure`'s `200` body. */
export interface MessageStructure {
  /** The receiving server confirmed the sender's domain; absent means no. */
  senderVerified?: boolean
  /** A calendar invitation, reply or cancellation the message carries; `null` otherwise. */
  invitation?: Invitation | null
  headers: MessageStructureHeaders
  size: number
  /** Path of the text body to show, if any. */
  text?: string
  /** Path of the HTML body to show, if any. */
  html?: string
  parts: MessagePart[]
  /** On a draft an assistant connection wrote: that connection. `null` or absent otherwise. */
  madeBy?: MadeBy | null
}

/** One entry of `GET /api/v1/trusted-senders`: a
 * sender whose remote content the signed-in user always loads. */
export interface TrustedSender {
  /** Lower-cased. */
  address: string
  createdAt: string
}

/** `GET`/`PATCH /api/v1/preferences`'s `200` body. The
 * document is as stored; `lib/preferences.ts` parses it. */
export interface PreferencesResponse {
  preferences: Record<string, unknown>
  /** `null` when nothing is saved. */
  updatedAt: string | null
}

/** One row of `GET .../conversations`. */
export interface ConversationRow {
  /** The newest member in the folder read, as `GET .../messages` returns it. */
  latest: MessageSummary
  count: number
  participants: { name: string; address: string }[]
  unread: boolean
  flagged: boolean
  /** A member carries `$Muted`. Absent from a page cached before the server sent it. */
  muted?: boolean
  hasAttachments: boolean
  /** Oldest first, Sent included. */
  members: MessageRef[]
}

export interface ConversationListResponse {
  uidValidity: number
  conversations: ConversationRow[]
  /** Opaque cursor for the next page; absent on the last. */
  nextBefore?: string
}

/** One member of `GET .../messages/{uid}/conversation`. */
export interface ConversationMember extends MessageRef {
  envelope: Envelope
  flags: string[]
  snippet: string
  hasAttachments: boolean
  messageId: string
  inReplyTo: string
}

export interface ConversationResponse {
  members: ConversationMember[]
  /** Only the newest 200 members came back. */
  truncated?: boolean
}

/** What an auto-reply sends. Days are `YYYY-MM-DD`. */
export interface AutoReplyInput {
  on: boolean
  subject: string
  body: string
  start?: string
  end?: string
  /** Each sender is answered at most once in this many days, 1–30. */
  days: number
}

/** `GET`/`PUT .../auto-reply`. Unavailable: the account has no Sieve server, or no vacation. */
export type AutoReply =
  | { available: false }
  | (AutoReplyInput & {
      available: true
      /** First and last days are supported. */
      dates: boolean
      /** On, but its last day has passed (UTC, Eigenpost's clock). */
      ended: boolean
      /** On, but its first day is still ahead. */
      scheduled: boolean
    })

/** One contact. */
export interface Contact {
  id: string
  name: string
  addresses: string[]
  note: string
}

/** Where the person's contacts are kept, and whether they can be reached now. */
export interface ContactsSource {
  kind: 'server' | 'imapio' // Contract value, kept from before the rename.
  available: boolean
  reason?: 'server_unreachable'
}

export interface ContactInput {
  name: string
  addresses: string[]
  note: string
}

/** `GET /api/v1/push/key`: the server's VAPID key, unless the operator
 * turned push off. */
export type PushKey = { enabled: true; publicKey: string } | { enabled: false }

/** `PUT /api/v1/push/devices`: one browser's push subscription, keys in base64url. */
export interface PushDevice {
  endpoint: string
  keys: { p256dh: string; auth: string }
}

/** `POST /api/v1/accounts/{id}/scheduled` 201: the message waiting in the Scheduled folder. */
export interface ScheduledMessageResponse {
  uid: number
  uidValidity: number
  /** RFC 3339. */
  sendAt: string
  /** `null` when the request had no `draftUid`. */
  draftRemoved: boolean | null
}

export type ScheduledState = 'waiting' | 'sending' | 'failed'

export type ScheduledFailure = 'rejected' | 'auth' | 'unreachable' | 'uncertain'

/** One message waiting in the Scheduled folder. */
export interface ScheduledItem {
  uid: number
  uidValidity: number
  /** RFC 3339. */
  sendAt: string
  state: ScheduledState
  failure: ScheduledFailure | null
}

/** `GET /api/v1/accounts/{id}/scheduled`: `folder` is `null` until the account has one; items
 * earliest `sendAt` first. */
export interface ScheduledList {
  folder: string | null
  items: ScheduledItem[]
}

/** `POST /api/v1/accounts/{id}/scheduled/{uid}/cancel` 200: the message is back in Drafts. */
export interface CancelScheduledResponse {
  draftUid: number
}

export type AssistantPermission = 'read' | 'draft'

/** One assistant connection; its secret is never part of it. Times are RFC 3339. */
export interface AssistantConnection {
  id: string
  name: string
  permission: AssistantPermission
  accounts: Array<{ id: string; address: string }>
  origin: 'secret' | 'sign_in'
  createdAt: string
  lastUsedAt: string | null
  revokedAt: string | null
}

/** `GET /api/v1/assistants`: `address` is where an assistant connects. */
export interface AssistantList {
  address: string
  connections: AssistantConnection[]
}

/** `POST /api/v1/assistants` 201: the only answer that carries the secret. */
export interface CreatedAssistant {
  connection: AssistantConnection
  secret: string
}

export type AssistantOutcome = 'ok' | 'refused' | 'failed'

/** One call an assistant made. No mail content. */
export interface AssistantActivityEntry {
  id: number
  at: string
  tool: string
  account: { id: string; address: string } | null
  folder: string | null
  count: number | null
  draftUid: number | null
  outcome: AssistantOutcome
  reason: string | null
}

/** `GET /api/v1/assistants/{id}/activity`: newest first; `next` is the `before` of the next page,
 * `null` on the last. */
export interface AssistantActivityPage {
  entries: AssistantActivityEntry[]
  next: number | null
}

/** `GET /api/v1/oauth/requests/{id}`: an assistant asking to connect by sign-in, and the accounts
 * the person can give it. */
export interface ConsentRequest {
  client: { name: string; uri: string; redirectHost: string }
  accounts: Array<{ id: string; address: string }>
}

/** Approve and deny both answer where to send the browser back to the assistant. */
export interface ConsentAnswer {
  redirect: string
}

// Administration of the bundled mail server (docs/api/administration.md).

/** `GET /api/v1/admin/domains`, one entry. Never waits on DNS: readiness is the last check's. */
export interface AdminDomain {
  domain: string
  /** The last check found the required records set; `null` when never checked. */
  ready: boolean | null
  /** When it was last checked; `null` when never. */
  checkedAt: string | null
  /** How many mailboxes have an address in it. */
  mailboxes: number
  /** Turned off: it refuses mail in and out. */
  disabled: boolean
  /** The mailbox taking mail for unknown addresses, or `null`. */
  catchAll: string | null
  /** A check for it is running now. */
  checking: boolean
  /** Its own webmail address in force, where its people sign in; "" when they sign in anywhere. */
  signInAt: string
}

/** `GET /api/v1/admin/domains/{domain}`: whether its mailboxes need a second factor (and mail apps an app password). */
export interface AdminDomainSecondFactor {
  /** `null` when the mail server doesn't say. */
  secondFactor: 'required' | 'optional' | null
}

/** `POST /api/v1/admin/domains`: the new domain, and whether a `servers` entry still sends it elsewhere. */
export interface AddedDomain extends AdminDomain {
  routedElsewhere: boolean
}

/** One area of a domain's DNS check. */
export interface DomainCheck {
  area: string
  ok: boolean
  errors: string[]
  warnings: string[]
  instructions: string[]
}

/** `GET /api/v1/admin/domains/{domain}/records`: no check. */
export interface DomainRecords {
  /** Each record as it goes in the zone file. */
  records: string[]
}

/** `GET` and `POST /api/v1/admin/domains/{domain}/checks`. */
export interface DomainChecks {
  /** `null` when it was never checked. */
  ready: boolean | null
  /** When the stored result was made; `null` when there is none. */
  checkedAt: string | null
  /** A check is running now; a fresh result follows. */
  checking: boolean
  checks: DomainCheck[]
}

/** How a mail app connects: implicit TLS or STARTTLS. */
export type ClientSecurity = 'tls' | 'starttls'

export interface ClientEndpoint {
  host: string
  port: number
  security: ClientSecurity
}

/** `GET /api/v1/admin/domains/{domain}/client-settings`. */
export interface ClientSettings {
  imap: ClientEndpoint
  smtp: ClientEndpoint
}

/** `GET /api/v1/admin/mailboxes?domain=&q=`, one entry. */
export interface AdminMailbox {
  address: string
  /** Its extra addresses. */
  addresses: string[]
  disabled: boolean
  /** Refuses every sign-in and sends only through submission with a send key; always false off the Eigenpost build of mox. */
  system: boolean
}

/** `GET /api/v1/admin/mailboxes/{address}`. Sizes in bytes; a limit of `0` is none. */
export interface AdminMailboxDetail extends AdminMailbox {
  /** A set-password link can be sent: false without system mail or for a system mailbox. */
  setPasswordLinks: boolean
  /** `""` when unset. */
  name: string
  storageUsed: number
  storageLimit: number
  /** Messages per day. */
  sendLimit: number
  /** First-time recipients per day. */
  newRecipientLimit: number
}

/** `GET /api/v1/admin/mailboxes/{address}/send-keys`, one entry: a system mailbox's password for submission. */
export interface SendKey {
  id: string
  /** 1–64 characters, unique per mailbox; shows as the client in the mailbox's sign-ins. */
  name: string
  createdAt: string
  /** `null` until first used. */
  lastUsedAt: string | null
}

/** `POST /api/v1/admin/mailboxes/{address}/send-keys`: `key` (`epsk_…`) is in this answer only, never again. */
export interface CreatedSendKey extends SendKey {
  key: string
}

/** The body of `PATCH /api/v1/admin/mailboxes/{address}`: only what changes. */
export interface MailboxLimits {
  storageLimit?: number
  sendLimit?: number
  newRecipientLimit?: number
}

/**
 * A sign-in attempt at the mail server, grouped as it groups them: `count` attempts between
 * `firstAt` and `at`. `result` is `ok` or the server's failure (`badcreds`, `ratelimited`, …).
 */
export interface AdminSignIn {
  address: string
  result: string
  at: string
  firstAt: string
  count: number
  remoteIp: string
  protocol: string
  mechanism: string
  userAgent: string
}

/** `GET /api/v1/admin/queue`, one entry. */
export interface QueuedMessage {
  /** The mail server's number, as a string. */
  id: string
  from: string
  to: string
  subject: string
  size: number
  queuedAt: string
  attempts: number
  maxAttempts: number
  nextAttemptAt: string
  lastAttemptAt: string | null
  /** One line, or `null`. */
  lastError: string | null
  held: boolean
}

/** What `POST /api/v1/admin/queue/actions` does to the messages. */
export type QueueAction = 'retry' | 'hold' | 'release' | 'remove'

/** `POST /api/v1/admin/queue/actions`: the ids acted on, and those no longer queued. */
export interface QueueActionResult {
  done: string[]
  gone: string[]
}

/** `GET /api/v1/admin/queue/history`, one entry. */
export interface FinishedDelivery {
  id: string
  from: string
  to: string
  subject: string
  finishedAt: string
  delivered: boolean
  attempts: number
  lastError: string | null
}

/** Which finished deliveries `GET /api/v1/admin/queue/history` answers. */
export type HistoryResult = 'all' | 'failed' | 'delivered'

/** `GET /api/v1/admin/queue/history`'s filters; left out, each matches anything. */
export interface QueueHistoryFilters {
  domain?: string
  /** An address on this server. */
  mailbox?: string
  result?: HistoryResult
}

/** `GET /api/v1/admin/queue/hold-rules`, one entry: an empty field matches anything. */
export interface HoldRule {
  /** As a string. */
  id: string
  mailbox: string
  senderDomain: string
  recipientDomain: string
}

/** `POST /api/v1/admin/queue/hold-rules`: at least one field set. */
export type HoldRuleFields = Omit<HoldRule, 'id'>

/** `GET /api/v1/admin/mailboxes/{address}/suppressed`, one entry. */
export interface SuppressedAddress {
  address: string
  /** One line: the bounce or complaint, or why it was added by hand. */
  reason: string
  at: string
  /** Added by hand rather than after a bounce or complaint. */
  manual: boolean
}

/** `GET /api/v1/admin/deliverability/blocklists`, one entry. */
export interface BlocklistStatus {
  ip: string
  list: string
  listed: boolean
  detail: string
}

/** `GET /api/v1/admin/deliverability/reports`. */
export interface DeliverabilityReports {
  dmarc: Array<{ reporter: string; messages: number; passed: number; failed: number }>
  tls: Array<{ reporter: string; succeeded: number; failed: number }>
}

export type ReportKind = 'dmarc' | 'tls'

/** One report of `GET /api/v1/admin/deliverability/reports/{kind}`, newest first. */
export interface ReportSummary {
  /** The mail server's id, as a string. */
  id: string
  domain: string
  reporter: string
  start: string
  end: string
  passed: number
  failed: number
}

/** A DMARC report, `GET .../deliverability/reports/dmarc/{domain}/{id}`. Result words are the report's own. */
export interface DmarcReport {
  reporter: string
  start: string
  end: string
  policy: { domain: string; p: string; sp: string; pct: number }
  rows: Array<{
    sourceIp: string
    count: number
    disposition: string
    dkim: Array<{ domain: string; selector: string; result: string }>
    spf: Array<{ domain: string; result: string }>
  }>
}

/** A TLS report, `GET .../deliverability/reports/tls/{domain}/{id}`. `policy` is the policy's type. */
export interface TlsReport {
  reporter: string
  start: string
  end: string
  policies: Array<{
    policy: string
    successes: number
    failures: Array<{ type: string; sendingMta: string; receivingHost: string; count: number; reason: string }>
  }>
}

/** Where a domain's reports of one kind go: both `""` when it gets none. */
export interface ReportAddress {
  /** On the domain; receives the reports. */
  address: string
  /** A mailbox on this server that holds them. */
  mailbox: string
}

/** `GET`/`PUT /api/v1/admin/domains/{domain}/report-addresses`. */
export interface ReportAddresses {
  dmarc: ReportAddress
  tls: ReportAddress
}

export type SystemAddressKind = 'postmaster' | 'abuse' | 'noreply'

/** One of a domain's system addresses, `GET /api/v1/admin/domains/{domain}/system-addresses`. */
export interface SystemAddress {
  kind: SystemAddressKind
  address: string
  /** `in_use`: a mailbox has the address, which is left as it is. */
  state: 'ready' | 'missing' | 'in_use'
  /** Who its mail reaches; empty for `noreply`. */
  deliverTo: string[]
  /** Why `noreply` couldn't send last, `''` when it could. */
  problem: '' | 'no_key' | 'refused' | 'dns'
}

/** One of a domain's DKIM keys, `GET /api/v1/admin/domains/{domain}/dkim`. */
export interface DkimKey {
  selector: string
  signing: boolean
  /** The DNS record to publish, `""` when the server lists none. */
  record: string
  /** From the domain's latest checks; `null` before the first. */
  published: boolean | null
  /** When a key that stopped signing is removed. */
  removeAt: string | null
}

export type AttentionKind = 'domain_not_ready' | 'domain_unchecked' | 'queue_failing' | 'blocklisted' | 'sign_in_failures'

/**
 * Something on the server needing a look. `target` and `count` are `null` when not applicable;
 * `domain_not_ready` counts the required areas failing.
 */
export interface AttentionItem {
  kind: AttentionKind
  target: string | null
  count: number | null
}

/** `GET /api/v1/admin/overview`. */
export interface AdminOverview {
  counts: { domains: number; mailboxes: number; aliases: number; administrators: number; queued: number }
  attention: AttentionItem[]
  version: string
}

/** `GET /api/v1/admin/app`. */
export interface AdminAppInfo {
  /** Where Open webmail goes; `null` when the operator file doesn't say. */
  webmailUrl: string | null
  /** The mail server's version; `null` without a bundled one. */
  version: string | null
  /** Eigenpost runs the mail server: the pages that manage it work. */
  bundled: boolean
  /** The server's own public addresses, for the records an admin host needs; absent from older servers. */
  publicAddresses?: PublicAddresses
}

/** The server's public addresses; either is `null` when not known. */
export interface PublicAddresses {
  ipv4: string | null
  ipv6: string | null
}

/** `GET /api/v1/admin/users`, one entry. */
export interface AdminUser {
  id: string
  address: string
  administrator: boolean
  twoFactor: boolean
  createdAt: string
}

/** One change made in the admin app. */
export interface ActivityEntry {
  /** The contract doesn't fix its type; it is only used as a key. */
  id: string | number
  at: string
  user: { id: string; address: string }
  action: string
  target: string
}

/** `GET /api/v1/admin/activity`: `next` is the `before` value of the next page, or `null`. */
export interface ActivityPage {
  entries: ActivityEntry[]
  /** Sent back as it came; the contract doesn't fix its type. */
  next: string | number | null
}

/** `GET /api/v1/admin/aliases?domain=`, one entry; also the body of POST and PUT. */
export interface AdminAlias {
  address: string
  members: string[]
  /** Anyone may post to it, not only its members. */
  public: boolean
}

/** Where a provider's settings come from. */
export type AdminSettingSource = 'dashboard' | 'file' | 'none'

/** `GET /api/v1/admin/brands`, one entry: a named design and what it is given to. */
export interface AdminBrand {
  /** Opaque. */
  id: string
  name: string
  /** `null` when the brand sets none. */
  accent: string | null
  /** The accent in dark mode; `null` uses `accent` there. */
  accentDark: string | null
  /** `null` when the brand sets none. */
  radius: string | null
  /** The logo's height in CSS pixels, 16–64; `null` (or absent) for the default 24. */
  logoHeight?: number | null
  /** Dark mode's colours; `null` (or absent) when none is set. */
  surfaces?: BrandSurfaces | null
  /** Light mode's colours. */
  surfacesLight?: BrandSurfaces | null
  logoUrl: string | null
  /** The logo in dark mode; `null` shows `logoUrl` in both. */
  logoDarkUrl: string | null
  /** The square icon (PNG, at least 512×512); `null` when none. */
  iconUrl: string | null
  /** The browser tab's icon (SVG, or a square PNG of at least 32×32); `null` when none. */
  faviconUrl: string | null
  /** The language code the brand suggests; `null` when unset. */
  language: string | null
  /** Web addresses (host names). */
  hosts: string[]
  /** Mail domains. */
  domains: string[]
  /** People, by their sign-in address. */
  users: string[]
}

/** The fields of `POST /api/v1/admin/brands` and `PUT /api/v1/admin/brands/{id}`, sent as multipart with an optional `logo`. */
export interface AdminBrandFields {
  name: string
  accent: string
  /** Left out, or empty, for the light accent in both modes. */
  accentDark?: string
  /** A CSS length; left out for the default. */
  radius?: string
  /** A language code; empty for none. */
  language?: string
  /** 16–64; left out for the default. */
  logoHeight?: number
  /** Sent as JSON; only `#rrggbb` values, a key left out keeps the default. */
  surfaces?: BrandSurfaces
  surfacesLight?: BrandSurfaces
  /** Drops the stored logo. */
  removeLogo?: boolean
  removeLogoDark?: boolean
  removeIcon?: boolean
  removeFavicon?: boolean
}

/** The files sent with a brand's fields; each left out keeps what is stored. */
export interface AdminBrandFiles {
  logo?: File
  logoDark?: File
  icon?: File
  favicon?: File
}

/** `PUT /api/v1/admin/brands/{id}/assignments`: replaces the lists; each item leaves any other brand. */
export interface AdminBrandAssignments {
  hosts: string[]
  domains: string[]
  users: string[]
}

/** `GET /api/v1/admin/providers`, one entry. */
export interface AdminProvider {
  provider: SignInProvider
  configured: boolean
  source: AdminSettingSource
  /** `null` when the provider is not set up. */
  clientId: string | null
  /** Microsoft's tenant; null for Google. */
  tenant: string | null
  /** When the stored secret was set; null without one. */
  secretSetAt: string | null
  redirectUris: string[]
  consoleUrl: string
}

/** What a provider refused: the client id, the secret, or it couldn't be reached. */
export type ProviderProblem = 'client_id' | 'secret' | 'unreachable'

/** `POST /api/v1/admin/providers/{provider}/test`. */
export interface ProviderTestResult {
  ok: boolean
  problem: ProviderProblem | null
}

/** The body of `POST .../test` and `PUT /api/v1/admin/providers/{provider}`; `secret` left out keeps the stored one. */
export interface ProviderSettings {
  clientId: string
  secret?: string
  /** Microsoft's tenant; null for Google. */
  tenant: string | null
  /** The app's own directory, for testing a Microsoft app with a shared tenant; never stored. */
  directoryId?: string
}

/** A domain's look: the brand object of docs/api/pages-and-branding.md. */
export interface BrandPair {
  brand: string
  foreground: string
  text: string
}

export interface Brand {
  name: string
  logoUrl?: string
  /** The logo in dark mode; without it `logoUrl` shows in both. */
  logoDarkUrl?: string
  /** The square mark: app icon, and where there is no room for the logo. */
  iconUrl?: string
  /** The browser tab's icon; without it the icon, else Eigenpost's. */
  faviconUrl?: string
  light: BrandPair | null
  dark: BrandPair | null
  radius?: string
  /** The logo's height in CSS pixels where the full logo shows, 16–64; default 24. */
  logoHeight?: number
  /** Dark mode's colours; any key left out keeps the default. */
  surfaces?: BrandSurfaces
  /** Light mode's colours, the same keys. */
  surfacesLight?: BrandSurfaces
}

/** A mode's colours, each `#rrggbb`; a key left out keeps the default (for `logoBackground`, no plate). */
export interface BrandSurfaces {
  background?: string
  card?: string
  sidebar?: string
  muted?: string
  highlight?: string
  foreground?: string
  mutedForeground?: string
  sidebarForeground?: string
  border?: string
  input?: string
  /** A plate behind the logo and the compact mark, for a logo that doesn't show on the page. */
  logoBackground?: string
}

/** Where an operator setting comes from: set in the admin app, the operator file, or neither. */
export type SettingSource = 'dashboard' | 'file' | 'default'

/** One operator setting as `GET /api/v1/admin/settings` answers it. */
export interface Setting<T> {
  value: T
  source: SettingSource
  /** The operator file sets this key, whatever `source` is: what Reset goes back to. */
  fileSet: boolean
}

/** Who may, as patterns: `example.com`, `*.example.net`, `alice@example.org`. */
export interface AccessLists {
  allow: string[]
  block: string[]
}

/** Assistants are on or off for everyone who can sign in. */
export interface AssistantsSetting {
  enabled: boolean
}

export type ServerSecurity = 'tls' | 'starttls' | 'none'

/** One server's address, as setup and the settings take it. */
export interface ServerEndpoint {
  host: string
  port: number
  tls: ServerSecurity
}

/** The servers mail goes through for a server Eigenpost didn't install. */
export interface MailServer {
  imap: ServerEndpoint
  smtp: ServerEndpoint
  sieve: ServerEndpoint | null
}

export type MailServerPart = 'imap' | 'smtp' | 'sieve'

export interface MailServersSetting {
  default: MailServer | null
  domains: Array<{ domain: string; server: MailServer }>
}

export interface WebmailSetting {
  url: string
}

/**
 * The sender of Eigenpost's own mail (System emails); its password is never answered. `mailbox` is the
 * bundled server's system mailbox it sends from, `""` for another mail server; `name` is the display name
 * in `address`, `""` without one.
 */
export interface SystemMailSetting {
  address: string
  name: string
  mailbox: string
  smtp: ServerEndpoint
  username: string
  passwordSet: boolean
  invitations: InvitationMailSetting
}

/**
 * The sender of invitation mail; `address: ""` is off, and invitations then come from `systemMail`'s own
 * address. `mailbox` is its system mailbox when `systemMail` sends from one, `""` for the same sender.
 */
export interface InvitationMailSetting {
  address: string
  mailbox: string
  username: string
  passwordSet: boolean
}

/** `PUT settings/systemMail` from a system mailbox: Eigenpost fills in the rest. */
export interface SystemMailMailboxUpdate {
  mailbox: string
  name: string
  /** `""` sends invitations from `mailbox`. */
  invitations: { mailbox: string }
}

/** `PUT settings/systemMail` to another mail server: `password` and `invitations.password` left out keep the stored ones. */
export interface SystemMailServerUpdate {
  address: string
  smtp: ServerEndpoint
  username: string
  password?: string
  invitations: InvitationMailUpdate
}

export type SystemMailUpdate = SystemMailMailboxUpdate | SystemMailServerUpdate

export interface InvitationMailUpdate {
  address: string
  username: string
  password?: string
}

/** Which sender `settings/systemMail/test` tries. */
export type SystemMailTestSender = 'system' | 'invitations'

/** `POST settings/systemMail/test`: what is left out comes from the setting in force. */
export type SystemMailTest = (SystemMailMailboxUpdate | Partial<SystemMailServerUpdate>) & { which?: SystemMailTestSender }

/** Where a test of Eigenpost's sender stopped: reaching the server, TLS, signing in, or the message itself. */
export type SystemMailTestStage = 'connect' | 'tls' | 'auth' | 'send'

export interface AdminHostsSetting {
  hosts: string[]
}

/** A mail service outside this install whose accounts people may use here, in the order the settings answer them. */
export type ExternalService = 'google' | 'microsoft' | 'yahoo' | 'icloud' | 'fastmail' | 'zoho' | 'aol' | 'gmx'

/** What one external service's accounts may be used for; both default to true. */
export interface ExternalServiceRule {
  /** The service's addresses may sign in to the webmail. */
  signIn: boolean
  /** The service's addresses may be added as another account. */
  addAccount: boolean
}

/** `externalAccounts`: `GET` answers every service; `PUT` takes any of them and leaves the rest as they were. */
export interface ExternalAccountsSetting {
  services: Record<ExternalService, ExternalServiceRule>
}

export interface ExternalAccountsUpdate {
  services: Partial<Record<ExternalService, ExternalServiceRule>>
}

/**
 * One rule of `access`: what the addresses it covers may do. `match` is `own` (the bundled server's domains),
 * `service:<service>`, a pattern (`example.com`, `*.example.org`, `alice@example.net`), or `*` for everything else.
 */
export interface AccessRule {
  match: string
  signIn: boolean
  addAccount: boolean
}

/** One entry of a domain's own add list. */
export interface AccessAddRule {
  match: string
  addAccount: boolean
}

/**
 * A domain's own lists, for the people who signed in with one of its addresses: more webmail addresses they may sign
 * in at, and what they may add (`null`: the rules decide; a list: it alone decides).
 */
export interface AccessDomain {
  domain: string
  signInAt: string[]
  add: AccessAddRule[] | null
  /** What the domain's people may not add, and which of its addresses may not sign in, before `add` and the rules. */
  blocklist: string[]
}

/** `access`: `GET` answers `own` (with a bundled server), every service, the patterns in order, then `*`. */
export interface AccessSetting {
  rules: AccessRule[]
  domains: AccessDomain[]
  /** What may neither sign in nor be added, over the rules and the domains' lists: patterns and `service:<name>`. */
  blocklist: string[]
}

/** `GET /api/v1/admin/settings`. */
export interface OperatorSettings {
  signIn: Setting<AccessLists>
  addAccount: Setting<AccessLists>
  assistants: Setting<AssistantsSetting>
  mailServers: Setting<MailServersSetting>
  webmail: Setting<WebmailSetting>
  systemMail: Setting<SystemMailSetting>
  adminHosts: Setting<AdminHostsSetting>
  externalAccounts: Setting<ExternalAccountsSetting>
  access: Setting<AccessSetting>
}

/** What each key's `PUT` takes. */
export interface OperatorSettingUpdates {
  signIn: AccessLists
  addAccount: AccessLists
  assistants: AssistantsSetting
  mailServers: MailServersSetting
  webmail: WebmailSetting
  systemMail: SystemMailUpdate
  adminHosts: AdminHostsSetting
  externalAccounts: ExternalAccountsUpdate
  access: AccessSetting
}

export type OperatorSettingKey = keyof OperatorSettings

/** One name from `POST /api/v1/admin/settings/adminHosts/check`: its public A and AAAA addresses, and `ok`
 * when one of them is this server's. */
export interface AdminHostCheck {
  host: string
  ok: boolean
  addresses: string[]
}

/** `POST /api/v1/admin/settings/mailServers/test`. */
export interface MailServerTestResult {
  ok: boolean
  which: MailServerPart | null
}

/** `GET /api/v1/admin/keys`. */
export interface KeysState {
  keys: Array<{ id: string; createdAt: string; active: boolean }>
  /** Stored secrets are being sealed with the new key. */
  resealing: boolean
  /** The last resealing pass stopped before finishing: some secrets are still sealed with an older key. Rotating again clears it. */
  resealFailed: boolean
}

export type SetupStep = 'code' | 'server' | 'administrator' | 'signin' | 'hosts' | 'brand' | 'done'

/** `GET /api/v1/setup`. */
export interface SetupState {
  needed: boolean
  step: SetupStep
  /** A mail server Eigenpost installed was found. */
  bundled: boolean
  /** As `GET /api/v1/admin/app` has them; absent from older servers. */
  publicAddresses?: PublicAddresses
  /** The shortest password the first administrator's server takes; `null` when unknown, absent from older servers. */
  passwordMinLength?: number | null
}

/** `POST /api/v1/setup/server`. */
export type SetupServerRequest =
  | { kind: 'bundled' }
  | { kind: 'existing'; domain: string }
  | { kind: 'existing'; imap: ServerEndpoint; smtp: ServerEndpoint }

/** What `POST /api/v1/setup/server` found or tested. */
export interface SetupServerResult {
  imap: ServerEndpoint
  smtp: ServerEndpoint
  sieve: ServerEndpoint | null
}

/** How the source's administrator signs in as each mailbox (docs/api/moving-in.md). */
export type ImportForm = 'target%master' | 'target*master' | 'authzid'

/** The sign-in to the source: its administrator's, or each mailbox's own password. `form` left out, or `auto`, is read from the source. */
export type ImportLogin =
  | { kind: 'master'; user: string; password: string; form?: ImportForm | 'auto'; mailboxes: string[] }
  | { kind: 'per_mailbox'; passwords: Record<string, string> }

/** `POST /api/v1/admin/import`. */
export interface ImportRequest {
  /** `sieve` is the source's ManageSieve; absent looks on the IMAP host, port 4190. */
  source: ServerEndpoint & { sieve?: ServerEndpoint }
  login: ImportLogin
  domain: string
  /** The source's CardDAV address; absent copies no contacts. */
  contacts?: string
}

export type ImportJobState = 'running' | 'stopped' | 'finished'

export type ImportMailboxState = 'waiting' | 'copying' | 'done' | 'failed' | 'stopped'

export type ImportError =
  | 'source_sign_in_failed'
  | 'source_unavailable'
  | 'bundled_unavailable'
  | 'password_changed'
  | 'no_password'
  | 'rejected'
  | 'internal_error'
  /** `form: auto` couldn't tell which server the source is. */
  | 'form_unknown'
  /** Comes with `state: done`: the mail is in, the Sieve scripts aren't; the next run tries again. */
  | 'filters_failed'

/** One mailbox of an import job. */
export interface ImportMailbox {
  address: string
  state: ImportMailboxState
  folders: number
  foldersDone: number
  /** Messages at the source. */
  messages: number
  copied: number
  /** Already there. */
  skipped: number
  /** Cards copied; `null` when none were read. */
  contacts: number | null
  /** Sieve scripts now on the bundled server; `null` when none were read. */
  filters: number | null
  /** Scripts the bundled server refused. */
  filtersRefused: string[]
  /** `null` before the mailbox is reached. */
  password: 'kept' | 'reset' | null
  error: ImportError | null
  /** The sign-in form used; absent before the mailbox is reached and from older servers. */
  form?: ImportForm
}

/** `POST /api/v1/admin/import/probe`: what the source server is, found without signing in. */
export interface ImportProbe {
  server: 'stalwart' | 'dovecot' | 'unknown'
  /** ManageSieve answers where the import would look. */
  sieve: boolean
  /** The source's CardDAV address, when it publishes one. */
  contacts: string | null
}

/** An import job, as `GET /api/v1/admin/import/{id}` answers it. */
export interface ImportJob {
  id: string
  domain: string
  state: ImportJobState
  startedAt: string
  finishedAt: string | null
  mailboxes: ImportMailbox[]
  /** Every mailbox given a new password, for the administrator to set or invite. */
  resetPasswords: string[]
}

/** One of an account's calendars (docs/api/calendar.md). `id` is opaque, one path segment. */
export interface Calendar {
  id: string
  accountId: string
  name: string
  /** One of the eight event colours; `null` is drawn blue. */
  color: EventColor | null
  readOnly: boolean
}

/** What a phone's calendar app needs: the CalDAV address and the sign-in name. The password is
 * the mail password. */
export interface CalendarSync {
  url: string
  username: string
}

/** A phone's setup link: opened on the phone, it installs the calendar account. Good until `expiresAt`. */
export interface CalendarPhoneLink {
  url: string
  expiresAt: string
}

/** Why an account or link shows no calendars: no server found, a Google account that hasn't
 * allowed calendar access, or a Microsoft account. */
export type CalendarUnavailableReason = 'no_calendar_server' | 'calendar_access_needed' | 'provider_unsupported'

/** `GET /api/v1/accounts/{id}/calendars`, and the same under `/api/v1/calendar-links/{id}/`. */
export type CalendarsResponse =
  | {
      available: true
      sync: CalendarSync
      calendars: Calendar[]
      /** `google`: the calendars can't be created, renamed, recoloured or deleted here; their events can. */
      managed?: 'google'
      /** The Apple profile and the Android link are offered. */
      phoneSetup?: boolean
    }
  | { available: false; reason: CalendarUnavailableReason }

/** A calendar account linked without mail (`GET /api/v1/calendar-links`). */
export interface CalendarLink {
  id: string
  /** The address the person typed. */
  address: string
  /** The CalDAV address found or typed. */
  url: string
  username: string
  /** `needs_password`: the stored password stopped working. */
  status: 'ok' | 'needs_password'
}

/** The body of `POST /api/v1/calendar-links`. `username` empty means the address; `url` empty means find it. */
export interface CalendarLinkInput {
  address: string
  username: string
  password: string
  url: string
}

/** A read-only calendar link (`GET /api/v1/calendar-subscriptions`). */
export interface CalendarSubscription {
  id: string
  url: string
  name: string
  color: EventColor | null
  /** The last fetch failed; the copy shown is older. */
  stale: boolean
  fetchedAt: string
}

/** `GET /api/v1/calendar-subscriptions/{id}/events`: read-only events, `calendarId` the subscription's id. */
export interface SubscriptionEvents {
  events: CalendarEvent[]
  stale: boolean
}

/** One event an import couldn't write. */
export interface CalendarImportFailure {
  uid: string
  title: string
  reason: 'not_an_event' | 'invalid' | 'refused'
}

/** `POST …/calendars/{id}/import`. */
export interface CalendarImportResult {
  added: number
  updated: number
  failed: CalendarImportFailure[]
}

/** The body of calendar create (`name` required) and change (either or both; `color: null` removes it). */
export interface CalendarInput {
  name?: string
  color?: EventColor | null
}

export type AttendeeStatus = 'needs_action' | 'accepted' | 'tentative' | 'declined'

export interface Attendee {
  address: string
  name: string
  status: AttendeeStatus
}

export interface CalendarPerson {
  address: string
  name: string
}

/** How an event repeats; `custom` is a rule Eigenpost shows but can't edit, kept as it is on save. */
export type Repeat =
  | {
      freq: 'daily' | 'weekly' | 'monthly' | 'yearly'
      interval: number
      /** `YYYY-MM-DD`. At most one of `until` and `count`. */
      until?: string
      count?: number
    }
  | { custom: true }

/** An event's colour: iCalendar's `COLOR`, one of eight CSS colour names. */
export type EventColor = 'blue' | 'green' | 'red' | 'orange' | 'yellow' | 'purple' | 'pink' | 'teal'

/** One occurrence of an event, as drawn. Timed events carry RFC 3339 UTC times; all-day ones
 * `YYYY-MM-DD` with `end` exclusive. */
export interface CalendarEvent {
  calendarId: string
  /** Opaque, one path segment, shared by every occurrence of the event. */
  eventId: string
  etag: string
  /** The occurrence's original start for a repeating event; `null` for a single one. */
  occurrence: string | null
  title: string
  start: string
  end: string
  allDay: boolean
  /** IANA zone; `null` for floating and all-day events. */
  timeZone: string | null
  location: string
  /** `null` for none, drawn in the default blue. */
  color: EventColor | null
  notes: string
  reminderMinutes: number | null
  repeat: Repeat | null
  attendees: Attendee[]
  organizer: CalendarPerson | null
  /** The account's own answer when someone else organises the event. */
  myStatus: AttendeeStatus | null
}

/** The body of event create and change. */
export interface CalendarEventInput {
  calendarId: string
  title: string
  start: string
  end: string
  allDay: boolean
  timeZone: string | null
  location: string
  color: EventColor | null
  notes: string
  reminderMinutes: number | null
  repeat: Repeat | null
  attendees: { address: string; name: string }[]
}

/** Which occurrences a change or delete covers. */
export interface EventScope {
  scope: 'this' | 'all'
  /** Required with `scope: 'this'`. */
  occurrence?: string
}

/** A calendar message's `invitation` (docs/api/messages.md#invitations). */
export interface Invitation {
  method: 'request' | 'reply' | 'cancel'
  uid: string
  title: string
  start: string
  end: string
  allDay: boolean
  occurrence: string | null
  organizer: CalendarPerson | null
  from: string
  /** Own answer on a request, the sender's on a reply, `null` on a cancel. */
  status: AttendeeStatus | null
  inCalendar: boolean
  calendarId: string | null
  eventId: string | null
  /** The calendar holds a newer version; answering is refused. */
  outdated: boolean
}
