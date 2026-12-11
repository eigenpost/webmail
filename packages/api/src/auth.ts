// Sign-in, two-factor, verification, recovery, invitations and password changes.
import type {
  AddedFactor,
  AuthOptions,
  EmailFactorStart,
  FactorList,
  LoginRequest,
  LoginResult,
  MySignIn,
  PasskeyCredential,
  PasskeyFactorStart,
  PasskeyRequestOptions,
  PasskeySignInStart,
  MySession,
  ProviderIntent,
  ProviderMatch,
  RecoveryActionRow,
  RecoveryCodesResponse,
  SignInProvider,
  TotpFactorStart,
  TwoFactorEnrollResponse,
} from './types'
import { DEFAULT_BASE_URL, authorizedFetch, send, throwApiError } from './core'

/**
 * POST /api/v1/auth/login
 *
 * Validates mailbox credentials live and, on success, sets the session cookie
 * (`credentials: 'include'` per docs/api/accounts.md#sign-in). Resolves
 * with either `{status: 'ok', userId}` or `{status: 'two_factor_required',
 * pendingLoginToken}` — both are documented success outcomes, not thrown errors.
 * Throws `ApiError{status: 401, code: 'invalid_credentials'}`,
 * `ApiError{status: 429, code: 'too_many_attempts', retryAfterSeconds}`,
 * `ApiError{status: 403, code: 'human_check_failed'}` or
 * `ApiError{status: 502, code: 'imap_unavailable'}`, as the sign-in contract has it.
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
 * the first step: the second factor is as generic as the first).
 */
export async function completeTwoFactorLogin(
  req:
    | { pendingLoginToken: string; code: string; method?: 'email' }
    | { pendingLoginToken: string; passkey: PasskeyCredential },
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
 * POST /api/v1/auth/login/2fa/email: mails a 6-digit code to the recovery address, replacing the last
 * one; then complete with `method: 'email'`. `429 too_many_attempts` with `Retry-After` past 1 a minute
 * or 5 an hour.
 */
export async function sendTwoFactorEmailCode(pendingLoginToken: string, baseUrl: string = DEFAULT_BASE_URL): Promise<void> {
  const response = await send(`${baseUrl}/api/v1/auth/login/2fa/email`, {
    method: 'POST',
    credentials: 'include',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ pendingLoginToken }),
  })
  if (!response.ok) {
    await throwApiError(response)
  }
}

/**
 * POST /api/v1/auth/login/passkey/options: a passkey sign-in without the password, for mailboxes on
 * the bundled server. The token lasts 5 minutes and works once.
 */
export async function startPasskeySignIn(baseUrl: string = DEFAULT_BASE_URL): Promise<PasskeySignInStart> {
  const response = await send(`${baseUrl}/api/v1/auth/login/passkey/options`, { method: 'POST', credentials: 'include' })
  if (!response.ok) {
    await throwApiError(response)
  }
  return (await response.json()) as PasskeySignInStart
}

/**
 * POST /api/v1/auth/login/passkey: signs in as a password sign-in does. `401 invalid_credentials`
 * for an unknown, refused or expired passkey; `429 too_many_attempts`.
 */
export async function completePasskeySignIn(
  req: { passkeyToken: string; passkey: PasskeyCredential },
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<LoginResult> {
  const response = await send(`${baseUrl}/api/v1/auth/login/passkey`, {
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
 * logged out, per docs/api/accounts.md#sign-out, so this never throws on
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

export type VerifyAction = 'change_password' | 'change_recovery' | 'two_factor_on' | 'two_factor_manage' | 'app_password'
export type VerifyMethod = 'password' | 'email' | 'authenticator' | 'passkey'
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

/**
 * POST /api/v1/auth/verify/passkey: the WebAuthn request options for verifying this action with a passkey;
 * the browser's answer then goes to `verifyAction` as method `passkey`. `409 no_passkey` without one.
 */
export async function startPasskeyVerification(action: VerifyAction, baseUrl: string = DEFAULT_BASE_URL): Promise<PasskeyRequestOptions> {
  const response = await authorizedFetch(
    `${baseUrl}/api/v1/auth/verify/passkey`,
    { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ action }) },
    baseUrl,
  )
  if (!response.ok) {
    await throwApiError(response)
  }
  return ((await response.json()) as { options: PasskeyRequestOptions }).options
}

/** POST /api/v1/auth/verify: resolves with a grant for this one action. For a passkey, `secret` is its answer as JSON. */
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
export async function getAuthOptions(baseUrl: string = DEFAULT_BASE_URL): Promise<AuthOptions> {
  const response = await send(`${baseUrl}/api/v1/auth/options`, { method: 'GET' })
  if (!response.ok) {
    await throwApiError(response)
  }
  const body = (await response.json()) as Partial<AuthOptions>
  const providers = knownProviders(body.providers)
  // Only a provider set up here can be allowed; the narrower lists never add one.
  return {
    forgotPassword: body.forgotPassword === true,
    providers,
    signIn: knownProviders(body.signIn).filter((p) => providers.includes(p)),
    addAccount: knownProviders(body.addAccount).filter((p) => providers.includes(p)),
    turnstile: turnstileOption(body.turnstile),
    passkeys: body.passkeys === true,
  }
}

/** A missing or malformed `turnstile` reads as the check being off. */
function turnstileOption(value: unknown): { siteKey: string } | null {
  if (typeof value !== 'object' || value === null || !('siteKey' in value)) return null
  const { siteKey } = value
  return typeof siteKey === 'string' && siteKey !== '' ? { siteKey } : null
}

function knownProviders(value: unknown): SignInProvider[] {
  if (!Array.isArray(value)) return []
  return value.filter((p): p is SignInProvider => p === 'google' || p === 'microsoft')
}

/**
 * GET /api/v1/auth/providers/match: the provider that handles this address's mail, by its domain
 * or its MX hosts (null when none), and whether the operator set that provider up here.
 */
export async function matchProvider(
  email: string,
  signal?: AbortSignal,
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<ProviderMatch> {
  const response = await send(`${baseUrl}/api/v1/auth/providers/match?email=${encodeURIComponent(email)}`, {
    method: 'GET',
    signal,
  })
  if (!response.ok) {
    await throwApiError(response)
  }
  const { provider, configured } = (await response.json()) as { provider: unknown; configured: unknown }
  if (provider !== 'google' && provider !== 'microsoft') return { provider: null, configured: false }
  return { provider, configured: configured === true }
}

/**
 * Where a provider sign-in starts. The browser goes there as a full page load, not a fetch:
 * the backend sets its flow cookie and sends the page on to the provider.
 */
export function providerStartUrl(
  provider: SignInProvider,
  params: { intent: ProviderIntent; email?: string; account?: string },
  baseUrl: string = DEFAULT_BASE_URL,
): string {
  const query = new URLSearchParams({ intent: params.intent })
  const email = params.email?.trim()
  if (email) query.set('email', email)
  if (params.account) query.set('account', params.account)
  return `${baseUrl}/api/v1/auth/providers/${provider}/start?${query.toString()}`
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

/**
 * POST /api/v1/auth/password/forgot: answers the same for every address. `turnstileToken` only when
 * the sign-in options carry `turnstile`; a missing or refused one is 403 `human_check_failed`.
 */
export function requestPasswordReset(
  email: string,
  turnstileToken?: string,
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<void> {
  return postAuth('/api/v1/auth/password/forgot', turnstileToken === undefined ? { email } : { email, turnstileToken }, baseUrl)
}

/** POST /api/v1/auth/password/reset, from a reset link. `code` only once asked for. */
export function resetPassword(
  req: { token: string; newPassword: string; code?: string },
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<void> {
  return postAuth('/api/v1/auth/password/reset', req, baseUrl)
}

/**
 * POST /api/v1/auth/set-password/check: which mailbox a set-password link is for, without using it.
 * `410 link_invalid`; `429 too_many_attempts`.
 */
export async function checkSetPasswordLink(token: string, baseUrl: string = DEFAULT_BASE_URL): Promise<string> {
  const response = await send(`${baseUrl}/api/v1/auth/set-password/check`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ token }),
  })
  if (!response.ok) {
    await throwApiError(response)
  }
  return ((await response.json()) as { address: string }).address
}

/**
 * POST /api/v1/auth/set-password, from a set-password link: never signs in. `410 link_invalid`;
 * `422 password_rejected` and `502 imap_unavailable` keep the link valid; `429 too_many_attempts`.
 */
export function setPasswordFromLink(token: string, password: string, baseUrl: string = DEFAULT_BASE_URL): Promise<void> {
  return postAuth('/api/v1/auth/set-password', { token, password }, baseUrl)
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
  /** False when the user signs in through a provider and has no Eigenpost password. */
  hasPassword?: boolean
  /** The last change through Eigenpost; null when there's no record. */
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

/** GET /api/v1/auth/sign-ins: this user's sign-ins of the last 30 days, newest first. */
export async function listMySignIns(baseUrl: string = DEFAULT_BASE_URL): Promise<MySignIn[]> {
  const response = await authorizedFetch(`${baseUrl}/api/v1/auth/sign-ins`, { method: 'GET' }, baseUrl)
  if (!response.ok) {
    await throwApiError(response)
  }
  return (await response.json()) as MySignIn[]
}

/** POST /api/v1/auth/sessions/end-others: signs out every other session of this user; resolves with how many. */
export async function endOtherSessions(baseUrl: string = DEFAULT_BASE_URL): Promise<number> {
  const response = await authorizedFetch(`${baseUrl}/api/v1/auth/sessions/end-others`, { method: 'POST' }, baseUrl)
  if (!response.ok) {
    await throwApiError(response)
  }
  const body = (await response.json()) as { ended: number }
  return body.ended
}

/** GET /api/v1/auth/sessions: this user's sessions signed in now, the current one first. */
export async function listMySessions(baseUrl: string = DEFAULT_BASE_URL): Promise<MySession[]> {
  const response = await authorizedFetch(`${baseUrl}/api/v1/auth/sessions`, { method: 'GET' }, baseUrl)
  if (!response.ok) {
    await throwApiError(response)
  }
  return (await response.json()) as MySession[]
}

/**
 * DELETE /api/v1/auth/sessions/{id}: that session is signed out at its next request. `400
 * invalid_request` for the current one; `404 not_found` for an unknown or ended one.
 */
export async function endSession(id: string, baseUrl: string = DEFAULT_BASE_URL): Promise<void> {
  const response = await authorizedFetch(
    `${baseUrl}/api/v1/auth/sessions/${encodeURIComponent(id)}`,
    { method: 'DELETE' },
    baseUrl,
  )
  if (!response.ok) {
    await throwApiError(response)
  }
}

// A second factor kept by the bundled mail server (docs/api/accounts.md, "Second factor on the
// bundled server"). `grant` is a verification for `two_factor_manage` (or `two_factor_on` while the
// person has none); left out while setup is required, just after a password sign-in.

async function factorCall(path: string, method: string, body: unknown, baseUrl: string): Promise<Response> {
  const response = await authorizedFetch(
    `${baseUrl}/api/v1/auth/factors${path}`,
    body === undefined ? { method } : { method, headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) },
    baseUrl,
  )
  if (!response.ok) {
    await throwApiError(response)
  }
  return response
}

function withGrant(grant: string | undefined, rest: Record<string, unknown> = {}): Record<string, unknown> {
  return grant === undefined ? rest : { grant, ...rest }
}

/** GET /api/v1/auth/factors: `404 not_supported` for a mailbox elsewhere, which keeps Eigenpost's own two-factor. */
export async function listFactors(baseUrl: string = DEFAULT_BASE_URL): Promise<FactorList> {
  const response = await factorCall('', 'GET', undefined, baseUrl)
  return (await response.json()) as FactorList
}

/** POST /api/v1/auth/factors/totp: the secret for a new authenticator app; the token lasts 10 minutes. */
export async function startTotpFactor(grant: string | undefined, baseUrl: string = DEFAULT_BASE_URL): Promise<TotpFactorStart> {
  const response = await factorCall('/totp', 'POST', withGrant(grant), baseUrl)
  return (await response.json()) as TotpFactorStart
}

/** POST /api/v1/auth/factors/totp/finish: `422 invalid_code`. */
export async function finishTotpFactor(
  req: { enrollToken: string; code: string; name: string },
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<AddedFactor> {
  const response = await factorCall('/totp/finish', 'POST', req, baseUrl)
  return (await response.json()) as AddedFactor
}

/** POST /api/v1/auth/factors/passkey: the options for `navigator.credentials.create`. */
export async function startPasskeyFactor(grant: string | undefined, baseUrl: string = DEFAULT_BASE_URL): Promise<PasskeyFactorStart> {
  const response = await factorCall('/passkey', 'POST', withGrant(grant), baseUrl)
  return (await response.json()) as PasskeyFactorStart
}

/** POST /api/v1/auth/factors/passkey/finish: `422 invalid_credential`. */
export async function finishPasskeyFactor(
  req: { enrollToken: string; credential: PasskeyCredential; name: string },
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<AddedFactor> {
  const response = await factorCall('/passkey/finish', 'POST', req, baseUrl)
  return (await response.json()) as AddedFactor
}

/**
 * POST /api/v1/auth/factors/email: a code goes to the confirmed recovery address, or, for a person without
 * one, to `address`, which finishing confirms. `422 invalid_address` when it is needed and missing or refused;
 * `409 exists`.
 */
export async function startEmailFactor(
  grant: string | undefined,
  address?: string,
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<EmailFactorStart> {
  const response = await factorCall('/email', 'POST', withGrant(grant, address === undefined ? {} : { address }), baseUrl)
  return (await response.json()) as EmailFactorStart
}

/** POST /api/v1/auth/factors/email/finish: `422 invalid_code`. */
export async function finishEmailFactor(
  req: { enrollToken: string; code: string },
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<AddedFactor> {
  const response = await factorCall('/email/finish', 'POST', req, baseUrl)
  return (await response.json()) as AddedFactor
}

/** DELETE /api/v1/auth/factors/{id}: `409 last_factor` when the domain requires one. */
export async function removeFactor(id: string, grant: string, baseUrl: string = DEFAULT_BASE_URL): Promise<void> {
  await factorCall(`/${encodeURIComponent(id)}`, 'DELETE', { grant }, baseUrl)
}

/** POST /api/v1/auth/factors/recovery-codes: ten new codes, replacing the old ones. */
export async function renewFactorRecoveryCodes(grant: string, baseUrl: string = DEFAULT_BASE_URL): Promise<RecoveryCodesResponse> {
  const response = await factorCall('/recovery-codes', 'POST', { grant }, baseUrl)
  return (await response.json()) as RecoveryCodesResponse
}
