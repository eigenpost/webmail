// The administrators' dashboard of the bundled mail server: domains, mailboxes, addresses, aliases,
// brands, sign-in providers, outgoing mail, deliverability, sign-ins, administrators and activity
// (docs/api/administration.md).
import type {
  ActivityPage,
  AdminAlias,
  AppPassword,
  AdminAppInfo,
  AdminBrand,
  AdminBrandAssignments,
  AdminBrandFields,
  AdminBrandFiles,
  AdminHostCheck,
  AddedDomain,
  AdminDomain,
  AdminDomainSecondFactor,
  AdminMailbox,
  AdminMailboxDetail,
  CreatedSendKey,
  AdminOverview,
  AdminProvider,
  AdminSignIn,
  AdminUser,
  MySession,
  BlocklistStatus,
  ClientSettings,
  DeliverabilityReports,
  DkimKey,
  DmarcReport,
  DomainChecks,
  DomainRecords,
  Factor,
  FinishedDelivery,
  HoldRule,
  HoldRuleFields,
  ImportJob,
  ImportProbe,
  ImportRequest,
  KeysState,
  MailServer,
  SystemMailTest,
  MailServerTestResult,
  OperatorSettingKey,
  OperatorSettings,
  OperatorSettingUpdates,
  MailboxLimits,
  QueuedMessage,
  QueueAction,
  QueueActionResult,
  ReportAddresses,
  ReportKind,
  ReportSummary,
  TlsReport,
  QueueHistoryFilters,
  ProviderSettings,
  ProviderTestResult,
  SendKey,
  ServerEndpoint,
  SignInProvider,
  SuppressedAddress,
  SystemAddress,
  SystemAddressKind,
} from './types'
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

/** POST /api/v1/admin/domains: also creates its `postmaster@`; `routedElsewhere` when a `servers` entry still sends it elsewhere. */
export async function addDomain(domain: string, baseUrl: string = DEFAULT_BASE_URL): Promise<AddedDomain> {
  const response = await call('/domains', json('POST', { domain }), baseUrl)
  return (await response.json()) as AddedDomain
}

/** DELETE /api/v1/admin/domains/{domain}: `409 domain_not_empty` while it has mailboxes. */
export async function removeDomain(domain: string, baseUrl: string = DEFAULT_BASE_URL): Promise<void> {
  await call(`/domains/${part(domain)}`, { method: 'DELETE' }, baseUrl)
}

/** GET /api/v1/admin/domains/{domain}/records: the records to set, without checking them. */
export async function getDomainRecords(domain: string, baseUrl: string = DEFAULT_BASE_URL): Promise<DomainRecords> {
  const response = await call(`/domains/${part(domain)}/records`, { method: 'GET' }, baseUrl)
  const body = (await response.json()) as Partial<DomainRecords>
  return { records: body.records ?? [] }
}

/** GET /api/v1/admin/domains/{domain}/checks: the stored result at once; `checking` while a fresh one is on its way. */
export async function getDomainChecks(domain: string, baseUrl: string = DEFAULT_BASE_URL): Promise<DomainChecks> {
  const response = await call(`/domains/${part(domain)}/checks`, { method: 'GET' }, baseUrl)
  return (await response.json()) as DomainChecks
}

/** POST /api/v1/admin/domains/{domain}/checks: checks afresh and waits. */
export async function recheckDomain(domain: string, baseUrl: string = DEFAULT_BASE_URL): Promise<DomainChecks> {
  const response = await call(`/domains/${part(domain)}/checks`, { method: 'POST' }, baseUrl)
  return (await response.json()) as DomainChecks
}

/** PUT /api/v1/admin/domains/{domain}/catch-all: the mailbox for unknown addresses, or none. */
export async function setCatchAll(domain: string, mailbox: string | null, baseUrl: string = DEFAULT_BASE_URL): Promise<void> {
  await call(`/domains/${part(domain)}/catch-all`, json('PUT', { mailbox }), baseUrl)
}

/** GET /api/v1/admin/domains/{domain}/second-factor: whether its mailboxes need a second factor. */
export async function getDomainSecondFactor(domain: string, baseUrl: string = DEFAULT_BASE_URL): Promise<AdminDomainSecondFactor> {
  const response = await call(`/domains/${part(domain)}/second-factor`, { method: 'GET' }, baseUrl)
  const body = (await response.json()) as { required?: unknown }
  // Anything else comes from a server that doesn't keep second factors.
  if (typeof body.required !== 'boolean') return { secondFactor: null }
  return { secondFactor: body.required ? 'required' : 'optional' }
}

/** PUT /api/v1/admin/domains/{domain}/second-factor: required also keeps mail apps to app passwords. */
export async function setDomainSecondFactor(domain: string, required: boolean, baseUrl: string = DEFAULT_BASE_URL): Promise<void> {
  await call(`/domains/${part(domain)}/second-factor`, json('PUT', { required }), baseUrl)
}

/** POST /api/v1/admin/domains/{domain}/disabled: turning off needs the domain typed as `confirm`. */
export async function setDomainDisabled(
  domain: string,
  disabled: boolean,
  confirm?: string,
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<void> {
  await call(`/domains/${part(domain)}/disabled`, json('POST', confirm === undefined ? { disabled } : { disabled, confirm }), baseUrl)
}

/** GET /api/v1/admin/domains/{domain}/client-settings: what a mail app needs to connect. */
export async function getClientSettings(domain: string, baseUrl: string = DEFAULT_BASE_URL): Promise<ClientSettings> {
  const response = await call(`/domains/${part(domain)}/client-settings`, { method: 'GET' }, baseUrl)
  return (await response.json()) as ClientSettings
}

/** GET /api/v1/admin/mailboxes?domain=&q=: `q` matches any of a mailbox's addresses. */
export async function listMailboxes(domain: string, q: string = '', baseUrl: string = DEFAULT_BASE_URL): Promise<AdminMailbox[]> {
  const query = q ? `&q=${part(q)}` : ''
  const response = await call(`/mailboxes?domain=${part(domain)}${query}`, { method: 'GET' }, baseUrl)
  return (await response.json()) as AdminMailbox[]
}

/** GET /api/v1/admin/mailboxes/{address}. */
export async function getMailbox(address: string, baseUrl: string = DEFAULT_BASE_URL): Promise<AdminMailboxDetail> {
  const response = await call(`/mailboxes/${part(address)}`, { method: 'GET' }, baseUrl)
  return (await response.json()) as AdminMailboxDetail
}

/** PATCH /api/v1/admin/mailboxes/{address}: its storage and sending limits; answers the mailbox. */
export async function patchMailbox(address: string, limits: MailboxLimits, baseUrl: string = DEFAULT_BASE_URL): Promise<AdminMailboxDetail> {
  const response = await call(`/mailboxes/${part(address)}`, json('PATCH', limits), baseUrl)
  return (await response.json()) as AdminMailboxDetail
}

/** GET /api/v1/admin/mailboxes/{address}/sign-ins: newest first, at most 50. */
export async function listMailboxSignIns(address: string, baseUrl: string = DEFAULT_BASE_URL): Promise<AdminSignIn[]> {
  const response = await call(`/mailboxes/${part(address)}/sign-ins`, { method: 'GET' }, baseUrl)
  return (await response.json()) as AdminSignIn[]
}

/** GET /api/v1/admin/mailboxes/{address}/suppressed: addresses the mailbox's mail isn't sent to. */
export async function listSuppressed(address: string, baseUrl: string = DEFAULT_BASE_URL): Promise<SuppressedAddress[]> {
  const response = await call(`/mailboxes/${part(address)}/suppressed`, { method: 'GET' }, baseUrl)
  return (await response.json()) as SuppressedAddress[]
}

/** DELETE /api/v1/admin/mailboxes/{address}/suppressed/{suppressed}: mail to it is sent again. */
export async function removeSuppressed(address: string, suppressed: string, baseUrl: string = DEFAULT_BASE_URL): Promise<void> {
  await call(`/mailboxes/${part(address)}/suppressed/${part(suppressed)}`, { method: 'DELETE' }, baseUrl)
}

/** POST /api/v1/admin/mailboxes with a password. */
export async function addMailbox(address: string, password: string, baseUrl: string = DEFAULT_BASE_URL): Promise<AdminMailbox> {
  const response = await call('/mailboxes', json('POST', { address, password }), baseUrl)
  return (await response.json()) as AdminMailbox
}

/** POST /api/v1/admin/mailboxes as a system mailbox: no password; it sends only with send keys. */
export async function addSystemMailbox(address: string, baseUrl: string = DEFAULT_BASE_URL): Promise<AdminMailbox> {
  const response = await call('/mailboxes', json('POST', { address, system: true }), baseUrl)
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

/**
 * POST /api/v1/admin/mailboxes/{address}/set-password-link: mails `sendTo` a link to choose the mailbox's password,
 * cancelling any open one. `409 system_mailbox`, `422 invalid_address`, `404 unsupported` without system mail.
 */
export async function sendSetPasswordLink(address: string, sendTo: string, baseUrl: string = DEFAULT_BASE_URL): Promise<void> {
  await call(`/mailboxes/${part(address)}/set-password-link`, json('POST', { sendTo }), baseUrl)
}

/** PUT /api/v1/admin/mailboxes/{address}/system: `409 not_supported` off the Eigenpost build of mox. */
export async function setMailboxSystem(address: string, system: boolean, baseUrl: string = DEFAULT_BASE_URL): Promise<void> {
  await call(`/mailboxes/${part(address)}/system`, json('PUT', { system }), baseUrl)
}

/** GET /api/v1/admin/mailboxes/{address}/send-keys: oldest first, without the keys themselves. */
export async function listSendKeys(address: string, baseUrl: string = DEFAULT_BASE_URL): Promise<SendKey[]> {
  const response = await call(`/mailboxes/${part(address)}/send-keys`, { method: 'GET' }, baseUrl)
  return (await response.json()) as SendKey[]
}

/** POST /api/v1/admin/mailboxes/{address}/send-keys: the answer carries the key, the only time it is shown. */
export async function createSendKey(address: string, name: string, baseUrl: string = DEFAULT_BASE_URL): Promise<CreatedSendKey> {
  const response = await call(`/mailboxes/${part(address)}/send-keys`, json('POST', { name }), baseUrl)
  return (await response.json()) as CreatedSendKey
}

/** DELETE /api/v1/admin/mailboxes/{address}/send-keys/{id}: the key stops working at once. */
export async function removeSendKey(address: string, id: string, baseUrl: string = DEFAULT_BASE_URL): Promise<void> {
  await call(`/mailboxes/${part(address)}/send-keys/${part(id)}`, { method: 'DELETE' }, baseUrl)
}

/** GET /api/v1/admin/mailboxes/{address}/app-passwords: oldest first, without the passwords. 409 `not_supported` on another server. */
export async function listMailboxAppPasswords(address: string, baseUrl: string = DEFAULT_BASE_URL): Promise<AppPassword[]> {
  const response = await call(`/mailboxes/${part(address)}/app-passwords`, { method: 'GET' }, baseUrl)
  return (await response.json()) as AppPassword[]
}

/** DELETE /api/v1/admin/mailboxes/{address}/app-passwords/{id}: it stops working at once. An administrator never creates one. */
export async function removeMailboxAppPassword(address: string, id: string, baseUrl: string = DEFAULT_BASE_URL): Promise<void> {
  await call(`/mailboxes/${part(address)}/app-passwords/${part(id)}`, { method: 'DELETE' }, baseUrl)
}

/** GET /api/v1/admin/mailboxes/{address}/factors: its second factors, names only. */
export async function listMailboxFactors(address: string, baseUrl: string = DEFAULT_BASE_URL): Promise<Factor[]> {
  const response = await call(`/mailboxes/${part(address)}/factors`, { method: 'GET' }, baseUrl)
  return (await response.json()) as Factor[]
}

/**
 * POST /api/v1/admin/mailboxes/{address}/factors/reset: removes every factor and recovery code, signs
 * the mailbox out everywhere and removes its app passwords. `confirm` is the address, typed.
 */
export async function resetMailboxFactors(address: string, confirm: string, baseUrl: string = DEFAULT_BASE_URL): Promise<void> {
  await call(`/mailboxes/${part(address)}/factors/reset`, json('POST', { confirm }), baseUrl)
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

/** GET /api/v1/admin/brands: every brand, the operator file's included, and what each is given to. */
export async function listBrands(baseUrl: string = DEFAULT_BASE_URL): Promise<AdminBrand[]> {
  const response = await call('/brands', { method: 'GET' }, baseUrl)
  return ((await response.json()) as AdminBrand[] | null) ?? []
}

function brandForm(fields: AdminBrandFields, files: AdminBrandFiles): FormData {
  const form = new FormData()
  form.set('name', fields.name)
  form.set('accent', fields.accent)
  if (fields.accentDark !== undefined) form.set('accentDark', fields.accentDark)
  if (fields.radius !== undefined) form.set('radius', fields.radius)
  if (fields.language !== undefined) form.set('language', fields.language)
  if (fields.logoHeight !== undefined) form.set('logoHeight', String(fields.logoHeight))
  if (fields.surfaces !== undefined) form.set('surfaces', JSON.stringify(fields.surfaces))
  if (fields.surfacesLight !== undefined) form.set('surfacesLight', JSON.stringify(fields.surfacesLight))
  if (fields.removeLogo) form.set('removeLogo', 'true')
  if (fields.removeLogoDark) form.set('removeLogoDark', 'true')
  if (fields.removeIcon) form.set('removeIcon', 'true')
  if (fields.removeFavicon) form.set('removeFavicon', 'true')
  if (files.logo) form.set('logo', files.logo)
  if (files.logoDark) form.set('logoDark', files.logoDark)
  if (files.icon) form.set('icon', files.icon)
  if (files.favicon) form.set('favicon', files.favicon)
  return form
}

/** POST /api/v1/admin/brands: multipart, the fields and the files given; `409 brand_name_taken` for a name in use. */
export async function createBrand(fields: AdminBrandFields, files: AdminBrandFiles = {}, baseUrl: string = DEFAULT_BASE_URL): Promise<AdminBrand> {
  const response = await call('/brands', { method: 'POST', body: brandForm(fields, files) }, baseUrl)
  return (await response.json()) as AdminBrand
}

/** PUT /api/v1/admin/brands/{id}: as `createBrand`; the `remove…` fields drop a stored file. */
export async function updateBrand(
  id: string,
  fields: AdminBrandFields,
  files: AdminBrandFiles = {},
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<AdminBrand> {
  const response = await call(`/brands/${part(id)}`, { method: 'PUT', body: brandForm(fields, files) }, baseUrl)
  return (await response.json()) as AdminBrand
}

/** DELETE /api/v1/admin/brands/{id}. */
export async function deleteBrand(id: string, baseUrl: string = DEFAULT_BASE_URL): Promise<void> {
  await call(`/brands/${part(id)}`, { method: 'DELETE' }, baseUrl)
}

/** PUT /api/v1/admin/brands/{id}/assignments: replaces what the brand is given to. */
export async function setBrandAssignments(
  id: string,
  assignments: AdminBrandAssignments,
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<AdminBrand> {
  const response = await call(`/brands/${part(id)}/assignments`, json('PUT', assignments), baseUrl)
  return (await response.json()) as AdminBrand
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

/** `?a=1&b=2` from the values set, or `''` when none is. */
function queryString(values: Record<string, string | number | undefined>): string {
  const params = new URLSearchParams()
  for (const [key, value] of Object.entries(values)) {
    if (value !== undefined && value !== '') params.set(key, String(value))
  }
  const query = params.toString()
  return query ? `?${query}` : ''
}

/**
 * GET /api/v1/admin/sign-ins?result=&domain=: the mail server's sign-in attempts, failed first;
 * `domain` keeps those whose address is at it.
 */
export async function listSignIns(
  result: 'failed' | 'all',
  domain?: string,
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<AdminSignIn[]> {
  const response = await call(`/sign-ins${queryString({ result, domain })}`, { method: 'GET' }, baseUrl)
  return (await response.json()) as AdminSignIn[]
}

/** GET /api/v1/admin/queue?domain=: the messages waiting to leave, from or to `domain` when given. */
export async function listQueue(domain?: string, baseUrl: string = DEFAULT_BASE_URL): Promise<QueuedMessage[]> {
  const response = await call(`/queue${queryString({ domain })}`, { method: 'GET' }, baseUrl)
  return (await response.json()) as QueuedMessage[]
}

/**
 * POST /api/v1/admin/queue/actions: one action on several messages, at most 500. Messages no longer
 * queued come back in `gone`, not as an error.
 */
export async function queueAction(action: QueueAction, ids: string[], baseUrl: string = DEFAULT_BASE_URL): Promise<QueueActionResult> {
  const response = await call('/queue/actions', json('POST', { action, ids }), baseUrl)
  const body = (await response.json()) as Partial<QueueActionResult>
  return { done: body.done ?? [], gone: body.gone ?? [] }
}

/** POST /api/v1/admin/queue/{id}/retry: tries now. */
export async function retryQueued(id: string, baseUrl: string = DEFAULT_BASE_URL): Promise<void> {
  await call(`/queue/${part(id)}/retry`, { method: 'POST' }, baseUrl)
}

/** POST /api/v1/admin/queue/{id}/held: hold or release. */
export async function setQueuedHeld(id: string, held: boolean, baseUrl: string = DEFAULT_BASE_URL): Promise<void> {
  await call(`/queue/${part(id)}/held`, json('POST', { held }), baseUrl)
}

/** DELETE /api/v1/admin/queue/{id}: removed without a bounce. */
export async function removeQueued(id: string, baseUrl: string = DEFAULT_BASE_URL): Promise<void> {
  await call(`/queue/${part(id)}`, { method: 'DELETE' }, baseUrl)
}

/**
 * GET /api/v1/admin/queue/history?days=&domain=&mailbox=&result=: finished deliveries, failed first;
 * `days` 1–30. A mailbox not on this server is `400 invalid_request` with `field: "mailbox"`.
 */
export async function listQueueHistory(
  days: number,
  filters: QueueHistoryFilters = {},
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<FinishedDelivery[]> {
  const { domain, mailbox, result } = filters
  const response = await call(`/queue/history${queryString({ days, domain, mailbox, result })}`, { method: 'GET' }, baseUrl)
  return (await response.json()) as FinishedDelivery[]
}

/** GET /api/v1/admin/queue/hold-rules: new mail that matches one waits in the queue, held. */
export async function listHoldRules(baseUrl: string = DEFAULT_BASE_URL): Promise<HoldRule[]> {
  const response = await call('/queue/hold-rules', { method: 'GET' }, baseUrl)
  return (await response.json()) as HoldRule[]
}

/**
 * POST /api/v1/admin/queue/hold-rules: an empty field matches anything, but not all three; that and a
 * mailbox not on this server are `400 invalid_request` with `field: "mailbox"`.
 */
export async function addHoldRule(rule: HoldRuleFields, baseUrl: string = DEFAULT_BASE_URL): Promise<HoldRule> {
  const response = await call('/queue/hold-rules', json('POST', rule), baseUrl)
  return (await response.json()) as HoldRule
}

/** DELETE /api/v1/admin/queue/hold-rules/{id}: the messages it held stay held until released. */
export async function removeHoldRule(id: string, baseUrl: string = DEFAULT_BASE_URL): Promise<void> {
  await call(`/queue/hold-rules/${part(id)}`, { method: 'DELETE' }, baseUrl)
}

/** GET /api/v1/admin/deliverability/blocklists. */
export async function listBlocklists(baseUrl: string = DEFAULT_BASE_URL): Promise<BlocklistStatus[]> {
  const response = await call('/deliverability/blocklists', { method: 'GET' }, baseUrl)
  return (await response.json()) as BlocklistStatus[]
}

/** GET /api/v1/admin/deliverability/reports?domain=&days=: DMARC and TLS reports per sender. */
export async function getDeliverabilityReports(
  domain: string,
  days: number = 30,
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<DeliverabilityReports> {
  const response = await call(`/deliverability/reports?domain=${part(domain)}&days=${days}`, { method: 'GET' }, baseUrl)
  const body = (await response.json()) as Partial<DeliverabilityReports>
  return { dmarc: body.dmarc ?? [], tls: body.tls ?? [] }
}

/** GET /api/v1/admin/deliverability/reports/{kind}?domain=&days=: one domain's reports of a kind, newest first. */
export async function listReports(
  kind: ReportKind,
  domain: string,
  days: number = 30,
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<ReportSummary[]> {
  const response = await call(`/deliverability/reports/${kind}?domain=${part(domain)}&days=${days}`, { method: 'GET' }, baseUrl)
  return ((await response.json()) as ReportSummary[] | null) ?? []
}

/** GET /api/v1/admin/deliverability/reports/dmarc/{domain}/{id}. Lists the server sent as null read as empty. */
export async function getDmarcReport(domain: string, id: string, baseUrl: string = DEFAULT_BASE_URL): Promise<DmarcReport> {
  const response = await call(`/deliverability/reports/dmarc/${part(domain)}/${part(id)}`, { method: 'GET' }, baseUrl)
  const report = (await response.json()) as DmarcReport
  return {
    ...report,
    rows: (report.rows ?? []).map((row) => ({ ...row, dkim: row.dkim ?? [], spf: row.spf ?? [] })),
  }
}

/** GET /api/v1/admin/deliverability/reports/tls/{domain}/{id}. Lists the server sent as null read as empty. */
export async function getTlsReport(domain: string, id: string, baseUrl: string = DEFAULT_BASE_URL): Promise<TlsReport> {
  const response = await call(`/deliverability/reports/tls/${part(domain)}/${part(id)}`, { method: 'GET' }, baseUrl)
  const report = (await response.json()) as TlsReport
  return {
    ...report,
    policies: (report.policies ?? []).map((policy) => ({ ...policy, failures: policy.failures ?? [] })),
  }
}

/** GET /api/v1/admin/domains/{domain}/report-addresses: where the domain's DMARC and TLS reports go. */
export async function getReportAddresses(domain: string, baseUrl: string = DEFAULT_BASE_URL): Promise<ReportAddresses> {
  const response = await call(`/domains/${part(domain)}/report-addresses`, { method: 'GET' }, baseUrl)
  return (await response.json()) as ReportAddresses
}

/** PUT /api/v1/admin/domains/{domain}/report-addresses: both `""` turns that kind off. */
export async function setReportAddresses(domain: string, addresses: ReportAddresses, baseUrl: string = DEFAULT_BASE_URL): Promise<void> {
  await call(`/domains/${part(domain)}/report-addresses`, json('PUT', addresses), baseUrl)
}

/** GET /api/v1/admin/domains/{domain}/system-addresses. */
export async function listSystemAddresses(domain: string, baseUrl: string = DEFAULT_BASE_URL): Promise<SystemAddress[]> {
  const response = await call(`/domains/${part(domain)}/system-addresses`, { method: 'GET' }, baseUrl)
  return (await response.json()) as SystemAddress[]
}

/** PUT /api/v1/admin/domains/{domain}/system-addresses/{kind}: who postmaster or abuse reaches. */
export async function setSystemAddress(domain: string, kind: SystemAddressKind, deliverTo: string[], baseUrl: string = DEFAULT_BASE_URL): Promise<void> {
  await call(`/domains/${part(domain)}/system-addresses/${kind}`, json('PUT', { deliverTo }), baseUrl)
}

/** POST /api/v1/admin/system-addresses: makes every domain's missing ones; the domains it couldn't. */
export async function setUpSystemAddresses(baseUrl: string = DEFAULT_BASE_URL): Promise<{ failed: string[] }> {
  const response = await call('/system-addresses', { method: 'POST' }, baseUrl)
  return (await response.json()) as { failed: string[] }
}

/** GET /api/v1/admin/domains/{domain}/dkim: the domain's signing keys. */
export async function listDkimKeys(domain: string, baseUrl: string = DEFAULT_BASE_URL): Promise<DkimKey[]> {
  const response = await call(`/domains/${part(domain)}/dkim`, { method: 'GET' }, baseUrl)
  const body = (await response.json()) as { keys: DkimKey[] | null }
  return body.keys ?? []
}

/**
 * POST /api/v1/admin/domains/{domain}/dkim/rotate: signs with the spare and adds a new one. `409
 * spare_not_published` while the spare's record isn't seen yet, and for a domain with one key, which gets
 * its spare first.
 */
export async function rotateDkim(domain: string, baseUrl: string = DEFAULT_BASE_URL): Promise<DkimKey[]> {
  const response = await call(`/domains/${part(domain)}/dkim/rotate`, { method: 'POST' }, baseUrl)
  const body = (await response.json()) as { keys: DkimKey[] | null }
  return body.keys ?? []
}

/** DELETE /api/v1/admin/domains/{domain}/dkim/{selector}: `409 signing_key` on the key that signs. */
export async function removeDkimKey(domain: string, selector: string, baseUrl: string = DEFAULT_BASE_URL): Promise<void> {
  await call(`/domains/${part(domain)}/dkim/${part(selector)}`, { method: 'DELETE' }, baseUrl)
}

/** GET /api/v1/admin/overview: what needs attention, the counts and the mail server's version. */
export async function getOverview(baseUrl: string = DEFAULT_BASE_URL): Promise<AdminOverview> {
  const response = await call('/overview', { method: 'GET' }, baseUrl)
  return (await response.json()) as AdminOverview
}

/** GET /api/v1/admin/app: the webmail's address and the mail server's version. */
export async function getAdminApp(baseUrl: string = DEFAULT_BASE_URL): Promise<AdminAppInfo> {
  const response = await call('/app', { method: 'GET' }, baseUrl)
  return (await response.json()) as AdminAppInfo
}

/** GET /api/v1/admin/users: everyone with an Eigenpost sign-in, administrators first. */
export async function listUsers(baseUrl: string = DEFAULT_BASE_URL): Promise<AdminUser[]> {
  const response = await call('/users', { method: 'GET' }, baseUrl)
  return (await response.json()) as AdminUser[]
}

/** PUT /api/v1/admin/users/{id}/administrator: `409 last_administrator` when it would leave none. */
export async function setAdministrator(id: string, administrator: boolean, baseUrl: string = DEFAULT_BASE_URL): Promise<void> {
  await call(`/users/${part(id)}/administrator`, json('PUT', { administrator }), baseUrl)
}

/** POST /api/v1/admin/users/{id}/sign-out: ends every session of that person, this one too on oneself. */
export async function signOutUser(id: string, baseUrl: string = DEFAULT_BASE_URL): Promise<void> {
  await call(`/users/${part(id)}/sign-out`, { method: 'POST' }, baseUrl)
}

/** GET /api/v1/admin/users/{id}/sessions: that person's sessions signed in now; `current` marks this one. */
export async function listUserSessions(id: string, baseUrl: string = DEFAULT_BASE_URL): Promise<MySession[]> {
  const response = await call(`/users/${part(id)}/sessions`, { method: 'GET' }, baseUrl)
  return (await response.json()) as MySession[]
}

/**
 * DELETE /api/v1/admin/users/{id}/sessions/{sid}: ends that session; `404 not_found` for an unknown or
 * ended one, `400 invalid_request` for this one.
 */
export async function endUserSession(id: string, sessionId: string, baseUrl: string = DEFAULT_BASE_URL): Promise<void> {
  await call(`/users/${part(id)}/sessions/${part(sessionId)}`, { method: 'DELETE' }, baseUrl)
}

/**
 * GET /api/v1/admin/activity?user=&domain=&before=: newest first, 100 a page; `domain` keeps changes to
 * the domain or an address at it.
 */
export async function listActivity(
  options: { user?: string; domain?: string; before?: string | number } = {},
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<ActivityPage> {
  const query = queryString({ user: options.user, domain: options.domain, before: options.before })
  const response = await call(`/activity${query}`, { method: 'GET' }, baseUrl)
  return (await response.json()) as ActivityPage
}

/** GET /api/v1/admin/settings: every operator setting and where it comes from. */
export async function getSettings(baseUrl: string = DEFAULT_BASE_URL): Promise<OperatorSettings> {
  const response = await call('/settings', { method: 'GET' }, baseUrl)
  return (await response.json()) as OperatorSettings
}

/** PUT /api/v1/admin/settings/{key}: applies at once; `400 invalid_request` names the `field`. */
export async function putSetting<K extends OperatorSettingKey>(
  key: K,
  value: OperatorSettingUpdates[K],
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<OperatorSettings[K]> {
  const response = await call(`/settings/${part(key)}`, json('PUT', value), baseUrl)
  return (await response.json()) as OperatorSettings[K]
}

/** DELETE /api/v1/admin/settings/{key}: back to the operator file's value, or the default. */
export async function resetSetting(key: OperatorSettingKey, baseUrl: string = DEFAULT_BASE_URL): Promise<void> {
  await call(`/settings/${part(key)}`, { method: 'DELETE' }, baseUrl)
}

/** POST /api/v1/admin/settings/mailServers/test: whether each server answers; `which` is the first that didn't. */
export async function testMailServer(server: MailServer, baseUrl: string = DEFAULT_BASE_URL): Promise<MailServerTestResult> {
  const response = await call('/settings/mailServers/test', json('POST', server), baseUrl)
  return (await response.json()) as MailServerTestResult
}

/** POST /api/v1/admin/settings/systemMail/test: sends a test message to the signed-in administrator, nothing
 * saved; what the body leaves out comes from the setting in force. `422 system_mail_failed` names the `stage`. */
export async function testSystemMail(update: SystemMailTest, baseUrl: string = DEFAULT_BASE_URL): Promise<void> {
  await call('/settings/systemMail/test', json('POST', update), baseUrl)
}

/** GET /api/v1/admin/settings/systemMail/mailboxes: the bundled server's system mailboxes, sorted; `404
 * not_supported` without one. */
export async function listSystemMailboxes(baseUrl: string = DEFAULT_BASE_URL): Promise<string[]> {
  const response = await call('/settings/systemMail/mailboxes', { method: 'GET' }, baseUrl)
  const answer = (await response.json()) as { mailboxes: string[] }
  return answer.mailboxes
}

/** POST /api/v1/admin/settings/mailServers/find: a domain's servers, found as setup finds them; `404 not_found`
 * when nothing is found, `422 mail_server_unreachable` with `which` when one doesn't answer. */
export async function findMailServer(domain: string, baseUrl: string = DEFAULT_BASE_URL): Promise<MailServer> {
  const response = await call('/settings/mailServers/find', json('POST', { domain }), baseUrl)
  return (await response.json()) as MailServer
}

/** POST /api/v1/admin/settings/adminHosts/check: what each name resolves to, and whether that is this server. */
export async function checkAdminHosts(hosts: readonly string[], baseUrl: string = DEFAULT_BASE_URL): Promise<AdminHostCheck[]> {
  const response = await call('/settings/adminHosts/check', json('POST', { hosts }), baseUrl)
  return (await response.json()) as AdminHostCheck[]
}

/** GET /api/v1/admin/keys: the keys that seal stored secrets, whether a reseal is running, and whether the last one stopped. */
export async function listKeys(baseUrl: string = DEFAULT_BASE_URL): Promise<KeysState> {
  const response = await call('/keys', { method: 'GET' }, baseUrl)
  const body = (await response.json()) as Partial<KeysState>
  return { keys: body.keys ?? [], resealing: body.resealing === true, resealFailed: body.resealFailed === true }
}

/** POST /api/v1/admin/keys/rotate: a new active key; stored secrets are resealed in the background. */
export async function rotateKeys(baseUrl: string = DEFAULT_BASE_URL): Promise<void> {
  await call('/keys/rotate', { method: 'POST' }, baseUrl)
}


/** POST /api/v1/admin/import: starts copying a domain's mailboxes in; `409 import_running` while one runs. */
export async function startImport(request: ImportRequest, baseUrl: string = DEFAULT_BASE_URL): Promise<ImportJob> {
  const response = await call('/import', json('POST', request), baseUrl)
  return (await response.json()) as ImportJob
}

/** GET /api/v1/admin/import: every job since the server started, newest first. */
export async function listImports(baseUrl: string = DEFAULT_BASE_URL): Promise<ImportJob[]> {
  const response = await call('/import', { method: 'GET' }, baseUrl)
  return ((await response.json()) as ImportJob[] | null) ?? []
}

/** GET /api/v1/admin/import/{id}. */
export async function getImport(id: string, baseUrl: string = DEFAULT_BASE_URL): Promise<ImportJob> {
  const response = await call(`/import/${part(id)}`, { method: 'GET' }, baseUrl)
  return (await response.json()) as ImportJob
}

/** DELETE /api/v1/admin/import/{id}: answers once the job has stopped. */
export async function stopImport(id: string, baseUrl: string = DEFAULT_BASE_URL): Promise<void> {
  await call(`/import/${part(id)}`, { method: 'DELETE' }, baseUrl)
}

/** POST /api/v1/admin/import/probe: which server the source is, without signing in; `422 source_unreachable`. */
export async function probeImport(source: ServerEndpoint, baseUrl: string = DEFAULT_BASE_URL): Promise<ImportProbe> {
  const response = await call('/import/probe', json('POST', { source }), baseUrl)
  return (await response.json()) as ImportProbe
}

/**
 * POST /api/v1/admin/handoff: a one-use link, valid for a minute, that signs the same person in on
 * `host` (one of the admin hosts), where this page's session cookie isn't sent.
 */
export async function handoff(host: string, baseUrl: string = DEFAULT_BASE_URL): Promise<{ url: string }> {
  const response = await call('/handoff', json('POST', { host }), baseUrl)
  return (await response.json()) as { url: string }
}
