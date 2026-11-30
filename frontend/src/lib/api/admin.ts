// The administrators' dashboard of the bundled mail server: domains, mailboxes, addresses, aliases,
// brands and sign-in providers (docs/api/administration.md).
import type {
  AdminAlias,
  AdminBrand,
  AdminBrandFields,
  AdminDomain,
  AdminMailbox,
  AdminProvider,
  DomainRecords,
  ProviderSettings,
  ProviderTestResult,
  SignInProvider,
} from '@/lib/api-types'
import { DEFAULT_BASE_URL, authorizedFetch, throwApiError } from './core'
import type { Invitation } from './auth'

const ADMIN = '/api/v1/admin'

async function call(path: string, init: RequestInit, baseUrl: string): Promise<Response> {
  const response = await authorizedFetch(`${baseUrl}${ADMIN}${path}`, init, baseUrl)
  if (!response.ok) {
    await throwApiError(response)
  }
  return response
}

function json(method: string, body: unknown): RequestInit {
  return { method, headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) }
}

const part = encodeURIComponent

/** GET /api/v1/admin/domains. */
export async function listDomains(baseUrl: string = DEFAULT_BASE_URL): Promise<AdminDomain[]> {
  const response = await call('/domains', { method: 'GET' }, baseUrl)
  return (await response.json()) as AdminDomain[]
}

/** POST /api/v1/admin/domains: also creates its `postmaster@`. */
export async function addDomain(domain: string, baseUrl: string = DEFAULT_BASE_URL): Promise<AdminDomain> {
  const response = await call('/domains', json('POST', { domain }), baseUrl)
  return (await response.json()) as AdminDomain
}

/** DELETE /api/v1/admin/domains/{domain}: `409 domain_not_empty` while it has mailboxes. */
export async function removeDomain(domain: string, baseUrl: string = DEFAULT_BASE_URL): Promise<void> {
  await call(`/domains/${part(domain)}`, { method: 'DELETE' }, baseUrl)
}

/** GET /api/v1/admin/domains/{domain}/records: the records to set and how each area checks out. */
export async function getDomainRecords(domain: string, baseUrl: string = DEFAULT_BASE_URL): Promise<DomainRecords> {
  const response = await call(`/domains/${part(domain)}/records`, { method: 'GET' }, baseUrl)
  const body = (await response.json()) as Partial<DomainRecords>
  return { records: body.records ?? [], checks: body.checks ?? [] }
}

/** GET /api/v1/admin/mailboxes?domain=. */
export async function listMailboxes(domain: string, baseUrl: string = DEFAULT_BASE_URL): Promise<AdminMailbox[]> {
  const response = await call(`/mailboxes?domain=${part(domain)}`, { method: 'GET' }, baseUrl)
  return (await response.json()) as AdminMailbox[]
}

/** POST /api/v1/admin/mailboxes with a password. */
export async function addMailbox(address: string, password: string, baseUrl: string = DEFAULT_BASE_URL): Promise<AdminMailbox> {
  const response = await call('/mailboxes', json('POST', { address, password }), baseUrl)
  return (await response.json()) as AdminMailbox
}

/** POST /api/v1/admin/mailboxes by invitation: mails `invite` a link to set the password. */
export async function inviteMailbox(address: string, invite: string, baseUrl: string = DEFAULT_BASE_URL): Promise<Invitation> {
  const response = await call('/mailboxes', json('POST', { address, invite }), baseUrl)
  return (await response.json()) as Invitation
}

/** POST /api/v1/admin/mailboxes/{address}/password: the old one stops working at once. */
export async function setMailboxPassword(address: string, password: string, baseUrl: string = DEFAULT_BASE_URL): Promise<void> {
  await call(`/mailboxes/${part(address)}/password`, json('POST', { password }), baseUrl)
}

/** POST /api/v1/admin/mailboxes/{address}/disabled. */
export async function setMailboxDisabled(address: string, disabled: boolean, baseUrl: string = DEFAULT_BASE_URL): Promise<void> {
  await call(`/mailboxes/${part(address)}/disabled`, json('POST', { disabled }), baseUrl)
}

/** DELETE /api/v1/admin/mailboxes/{address}: `confirm` must be the address, typed. */
export async function deleteMailbox(address: string, confirm: string, baseUrl: string = DEFAULT_BASE_URL): Promise<void> {
  await call(`/mailboxes/${part(address)}`, json('DELETE', { confirm }), baseUrl)
}

/** POST /api/v1/admin/mailboxes/{address}/addresses: an extra address for the mailbox; answers the mailbox. */
export async function addMailboxAddress(address: string, extra: string, baseUrl: string = DEFAULT_BASE_URL): Promise<AdminMailbox> {
  const response = await call(`/mailboxes/${part(address)}/addresses`, json('POST', { address: extra }), baseUrl)
  return (await response.json()) as AdminMailbox
}

/** DELETE /api/v1/admin/mailboxes/{address}/addresses/{extra}. */
export async function removeMailboxAddress(address: string, extra: string, baseUrl: string = DEFAULT_BASE_URL): Promise<void> {
  await call(`/mailboxes/${part(address)}/addresses/${part(extra)}`, { method: 'DELETE' }, baseUrl)
}

/** GET /api/v1/admin/aliases?domain=. */
export async function listAliases(domain: string, baseUrl: string = DEFAULT_BASE_URL): Promise<AdminAlias[]> {
  const response = await call(`/aliases?domain=${part(domain)}`, { method: 'GET' }, baseUrl)
  return (await response.json()) as AdminAlias[]
}

/** POST /api/v1/admin/aliases. */
export async function addAlias(alias: AdminAlias, baseUrl: string = DEFAULT_BASE_URL): Promise<AdminAlias> {
  const response = await call('/aliases', json('POST', alias), baseUrl)
  return (await response.json()) as AdminAlias
}

/** PUT /api/v1/admin/aliases/{address}: its members and who may post. */
export async function updateAlias(alias: AdminAlias, baseUrl: string = DEFAULT_BASE_URL): Promise<AdminAlias> {
  const response = await call(`/aliases/${part(alias.address)}`, json('PUT', alias), baseUrl)
  return (await response.json()) as AdminAlias
}

/** DELETE /api/v1/admin/aliases/{address}. */
export async function deleteAlias(address: string, baseUrl: string = DEFAULT_BASE_URL): Promise<void> {
  await call(`/aliases/${part(address)}`, { method: 'DELETE' }, baseUrl)
}

/** GET /api/v1/admin/brands/{domain}. */
export async function getBrand(domain: string, baseUrl: string = DEFAULT_BASE_URL): Promise<AdminBrand> {
  const response = await call(`/brands/${part(domain)}`, { method: 'GET' }, baseUrl)
  return (await response.json()) as AdminBrand
}

/** PUT /api/v1/admin/brands/{domain}: multipart, the fields and an optional `logo` (`removeLogo` drops the stored one). */
export async function putBrand(
  domain: string,
  fields: AdminBrandFields,
  logo?: File,
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<AdminBrand> {
  const form = new FormData()
  form.set('name', fields.name)
  form.set('accent', fields.accent)
  if (fields.radius !== undefined) form.set('radius', fields.radius)
  if (fields.removeLogo) form.set('removeLogo', 'true')
  if (logo) form.set('logo', logo)
  const response = await call(`/brands/${part(domain)}`, { method: 'PUT', body: form }, baseUrl)
  return (await response.json()) as AdminBrand
}

/** DELETE /api/v1/admin/brands/{domain}: back to the operator file's brand. */
export async function deleteBrand(domain: string, baseUrl: string = DEFAULT_BASE_URL): Promise<void> {
  await call(`/brands/${part(domain)}`, { method: 'DELETE' }, baseUrl)
}

/** GET /api/v1/admin/providers. */
export async function listProviders(baseUrl: string = DEFAULT_BASE_URL): Promise<AdminProvider[]> {
  const response = await call('/providers', { method: 'GET' }, baseUrl)
  return (await response.json()) as AdminProvider[]
}

/** POST /api/v1/admin/providers/{provider}/test: whether the provider takes these settings. */
export async function testProvider(
  provider: SignInProvider,
  settings: ProviderSettings,
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<ProviderTestResult> {
  const response = await call(`/providers/${part(provider)}/test`, json('POST', settings), baseUrl)
  return (await response.json()) as ProviderTestResult
}

/** PUT /api/v1/admin/providers/{provider}: tested first; `422 provider_test_failed` carries the `problem`. */
export async function putProvider(
  provider: SignInProvider,
  settings: ProviderSettings,
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<void> {
  await call(`/providers/${part(provider)}`, json('PUT', settings), baseUrl)
}

/** DELETE /api/v1/admin/providers/{provider}: back to the operator file's settings, or off. */
export async function deleteProvider(provider: SignInProvider, baseUrl: string = DEFAULT_BASE_URL): Promise<void> {
  await call(`/providers/${part(provider)}`, { method: 'DELETE' }, baseUrl)
}
