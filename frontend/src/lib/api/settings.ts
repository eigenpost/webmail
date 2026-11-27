// Signatures, trusted senders and preferences.
import type { AccountListItem, PreferencesResponse, Signature, TrustedSender } from '@/lib/api-types'
import { DEFAULT_BASE_URL, authorizedFetch, throwApiError } from './core'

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
