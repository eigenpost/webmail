// The signed-in user's mail accounts.
import type {
  AccountConfigRequest,
  AccountListItem,
  AddAccountByEmailRequest,
  AppleDeviceLink,
  AppPasswordList,
  AppPasswordScope,
  CreatedAppPassword,
  JunkSettings,
} from './types'
import { DEFAULT_BASE_URL, authorizedFetch, throwApiError } from './core'

/**
 * GET /api/v1/accounts
 *
 * Lists the caller's own Mail Accounts, unwrapping the `{ accounts: [...] }` envelope
 * per docs/api/accounts.md#list-accounts. Goes through `authorizedFetch` —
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
 * GET /api/v1/accounts/{accountID}/junk: the account's junk handling on the bundled mail server.
 * Throws `ApiError` 409 `needs_bundled_server` for an account on any other server.
 */
export async function getJunkSettings(accountId: string, baseUrl: string = DEFAULT_BASE_URL): Promise<JunkSettings> {
  const response = await authorizedFetch(`${baseUrl}/api/v1/accounts/${encodeURIComponent(accountId)}/junk`, {}, baseUrl)
  if (!response.ok) {
    await throwApiError(response)
  }
  return (await response.json()) as JunkSettings
}

/**
 * PUT /api/v1/accounts/{accountID}/junk. Resolves on `204`. Throws `ApiError` 409
 * `needs_bundled_server` for an account on any other server, 400 `invalid_request` with `field`.
 */
export async function putJunkSettings(
  accountId: string,
  settings: JunkSettings,
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<void> {
  const response = await authorizedFetch(
    `${baseUrl}/api/v1/accounts/${encodeURIComponent(accountId)}/junk`,
    {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(settings),
    },
    baseUrl,
  )
  if (!response.ok) {
    await throwApiError(response)
  }
}

/**
 * GET /api/v1/accounts/{accountID}/app-passwords: the mailbox's app passwords, oldest first, and
 * whether it can have any (only a mailbox on the bundled server signed in with tokens can).
 */
export async function listAppPasswords(accountId: string, baseUrl: string = DEFAULT_BASE_URL): Promise<AppPasswordList> {
  const response = await authorizedFetch(`${baseUrl}/api/v1/accounts/${encodeURIComponent(accountId)}/app-passwords`, {}, baseUrl)
  if (!response.ok) {
    await throwApiError(response)
  }
  return (await response.json()) as AppPasswordList
}

/**
 * POST /api/v1/accounts/{accountID}/app-passwords with a grant for `app_password`. The answer carries
 * the password, the only time it is shown. Throws `ApiError` 409 `exists` for a name in use, 400
 * `invalid_request` (field `name` or `scope`), 403 `verification_required`, 409 `not_supported` and 409
 * `reauth_required`.
 */
export async function createAppPassword(
  accountId: string,
  request: { grant: string; name: string; scope: AppPasswordScope },
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<CreatedAppPassword> {
  const response = await authorizedFetch(
    `${baseUrl}/api/v1/accounts/${encodeURIComponent(accountId)}/app-passwords`,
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
  return (await response.json()) as CreatedAppPassword
}

/**
 * POST /api/v1/accounts/{accountID}/app-passwords/apple-link with a grant for `app_password`: an app
 * password made as by `createAppPassword`, carried in a profile the link downloads. Throws the same
 * errors as `createAppPassword`.
 */
export async function createAppleDeviceLink(
  accountId: string,
  request: { grant: string; name: string; scope: AppPasswordScope; description?: string },
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<AppleDeviceLink> {
  const response = await authorizedFetch(
    `${baseUrl}/api/v1/accounts/${encodeURIComponent(accountId)}/app-passwords/apple-link`,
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
  return (await response.json()) as AppleDeviceLink
}

/** DELETE /api/v1/accounts/{accountID}/app-passwords/{id}: it stops working at once. Throws `ApiError` 404 `not_found`. */
export async function removeAppPassword(accountId: string, id: string, baseUrl: string = DEFAULT_BASE_URL): Promise<void> {
  const response = await authorizedFetch(
    `${baseUrl}/api/v1/accounts/${encodeURIComponent(accountId)}/app-passwords/${encodeURIComponent(id)}`,
    { method: 'DELETE' },
    baseUrl,
  )
  if (!response.ok) {
    await throwApiError(response)
  }
}
