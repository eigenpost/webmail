/**
 * The admin app's External accounts page: every mail service outside this install whose accounts people
 * may use here, each on by default, with where its accounts may sign in and whether they may be added,
 * saved one service at a time. Google and Microsoft sign-in is also set up from here, as numbered
 * steps: open the provider's console, copy the redirect addresses into it, paste the client id and
 * secret (and Microsoft's tenant) back, test, then save. Save waits for a passing test; a refused id or
 * secret is named on its field. The last step is a note to copy for each client's IT administrator, who
 * allows the app in their organization. A provider shows whether it is set up, its settings and the note
 * folded under Details, and the steps under Change. The secret is write-only: once set, the card says when, with Replace. Every button
 * that can't be used says why beside it.
 */
import { useId, useState, type FormEvent, type ReactNode } from 'react'
import { ArrowRightIcon, CopyIcon, ExternalLinkIcon } from 'lucide-react'
import { AdminListSkeleton, AdminLoadError, ConfirmDialog, CopyButton, Disclosure, Facts, Page, PageHeader, Segmented, StatusBadge } from '@/sections/admin-shared'
import { RowMenu, UnavailableItem } from '@/data-table'
import { ChipPicker } from '@/chip-picker'
import { useDomains } from '@/domains-state'
import { useSettingSave } from '@/sections/settings-save'
import { Wizard, WizardActions, WizardDialog, type WizardMarks } from '@/wizard'
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@imapio/ui/components/alert-dialog'
import { Button, buttonVariants } from '@imapio/ui/components/button'
import { Card, CardContent, CardHeader, CardTitle } from '@imapio/ui/components/card'
import { DropdownMenuItem } from '@imapio/ui/components/dropdown-menu'
import { Input } from '@imapio/ui/components/input'
import { Label } from '@imapio/ui/components/label'
import { Notice } from '@imapio/ui/components/notice'
import { Switch } from '@imapio/ui/components/switch'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@imapio/ui/components/select'
import { UnavailableIf } from '@imapio/ui/components/unavailable'
import { useOfflineReason } from '@/offline'
import { useNotify } from '@imapio/ui/lib/notify'
import { useCopyText } from '@imapio/ui/hooks/use-copy-text'
import { adminErrorText, useAdminLoad } from '@/use-admin'
import { ApiError, deleteProvider, getSettings, listProviders, putProvider, resetSetting, testProvider } from '@imapio/api'
import type {
  AdminProvider,
  AdminSettingSource,
  ExternalAccountsSetting,
  ExternalService,
  ExternalServiceRule,
  ExternalSignInMode,
  ProviderProblem,
  ProviderSettings,
  Setting,
  SettingSource,
  SignInProvider,
} from '@imapio/api/types'
import { formatFullDate } from '@imapio/i18n/format-date'
import { SIGN_IN_PROVIDERS } from '@imapio/session/provider-sign-in'
import { useT, type Translate, type TranslationKey } from '@/i18n'

const PROVIDER_NAME: Record<SignInProvider, TranslationKey> = {
  google: 'admin.providers.google',
  microsoft: 'admin.providers.microsoft',
}

const SOURCE_TEXT: Record<AdminSettingSource, TranslationKey> = {
  dashboard: 'admin.source.dashboard',
  file: 'admin.source.file',
  none: 'admin.source.none',
}

/** Microsoft's shared tenants; anything else is one organization's tenant id. */
type TenantChoice = 'common' | 'organizations' | 'id'

/** The field a failed Test or Save names. */
type FieldProblem = 'client_id' | 'secret' | 'directoryId'

/** What Test and Save send: Microsoft's shared tenants also need the app's own directory, for the test only. */

/** The note for a client's IT administrator, which allows the app in their organization. */
function adminNote(provider: SignInProvider, clientId: string, tenant: string | null, t: Translate): string {
  if (provider === 'google') return t('admin.providers.note.google', { clientId })
  // A shared tenant asks any organization's administrator; a tenant id asks that one's.
  const authority = tenant === null || tenant === 'common' || tenant === 'organizations' || tenant === '' ? 'organizations' : tenant
  const link = `https://login.microsoftonline.com/${encodeURIComponent(authority)}/adminconsent?client_id=${encodeURIComponent(clientId)}`
  return t('admin.providers.note.microsoft', { link })
}

/** Text with **bold** parts (menu paths, names on screen) and `code` parts. */
function Rich({ text }: { text: string }) {
  const parts = text.split(/(\*\*[^*]+\*\*|`[^`]+`)/g).filter((part) => part !== '')
  return (
    <>
      {parts.map((part, index) =>
        part.startsWith('**') ? (
          <strong key={index} className="font-semibold text-foreground">
            {part.slice(2, -2)}
          </strong>
        ) : part.startsWith('`') ? (
          <code key={index} dir="ltr" className="rounded bg-muted px-1 py-0.5 font-mono text-xs text-foreground">
            {part.slice(1, -1)}
          </code>
        ) : (
          part
        ),
      )}
    </>
  )
}

/** A step's plain sentences. */
function Say({ text }: { text: string }) {
  return (
    <p className="text-sm text-muted-foreground">
      <Rich text={text} />
    </p>
  )
}

/** Values to copy, one per row: scopes, permissions, a command. */
function CopyList({ label, values, copyLabel }: { label: string; values: readonly string[]; copyLabel: (value: string) => string }) {
  return (
    <ul aria-label={label} className="flex flex-col gap-1">
      {values.map((value) => (
        <li key={value} className="flex items-start gap-1 rounded-md bg-muted/60 py-1 ps-2.5 pe-1">
          <code dir="ltr" className="min-w-0 flex-1 py-1 font-mono text-xs break-all">
            {value}
          </code>
          <CopyButton text={value} label={copyLabel(value)} />
        </li>
      ))}
    </ul>
  )
}

/** A short list of choices, each one line with its name in bold. */
function Choices({ items }: { items: readonly string[] }) {
  return (
    <ul className="flex list-disc flex-col gap-1 ps-5 text-sm text-muted-foreground">
      {items.map((item) => (
        <li key={item}>
          <Rich text={item} />
        </li>
      ))}
    </ul>
  )
}

const GOOGLE_SCOPES = ['openid', 'https://www.googleapis.com/auth/userinfo.email', 'https://mail.google.com/']
const MICROSOFT_PERMISSIONS = ['openid', 'email', 'offline_access', 'IMAP.AccessAsUser.All', 'SMTP.Send']

/** The webmail addresses the redirect addresses are on, for the one-command registration. */
function webmailOrigins(uris: readonly string[]): string[] {
  const origins = new Set<string>()
  for (const uri of uris) {
    try {
      origins.add(new URL(uri).origin)
    } catch (err) {
      console.warn('Not a redirect address', uri, err)
    }
  }
  return [...origins]
}

/** The note for the IT administrator, ready to copy. */
function AdminNote({ text }: { text: string }) {
  const t = useT()
  return (
    <div className="flex items-start gap-1 rounded-md bg-muted/60 py-1 ps-2.5 pe-1">
      <p className="min-w-0 flex-1 py-1 text-sm break-words whitespace-pre-wrap">{text}</p>
      <CopyButton text={text} label={t('admin.providers.copyNote')} />
    </div>
  )
}

export function ProvidersSection() {
  const t = useT()
  const settings = useAdminLoad(getSettings)
  const providers = useAdminLoad(listProviders)
  // A save or reset answers the setting as it now stands; it stands in for the loaded one from then on.
  const [current, setCurrent] = useState<Setting<ExternalAccountsSetting> | null>(null)
  const [resetOpen, setResetOpen] = useState(false)
  const setting = current ?? settings.data?.externalAccounts ?? null
  const error = settings.error ?? providers.error

  async function reset() {
    await resetSetting('externalAccounts')
    const fresh = await getSettings()
    setCurrent(fresh.externalAccounts)
  }

  const title = t('admin.section.providers')
  const resetText: TranslationKey = setting?.fileSet ? 'admin.settings.resetToFile' : 'admin.settings.resetToDefault'

  return (
    <Page width="form">
      <PageHeader title={title}>
        {setting !== null && (
          <>
            <StatusBadge tone="neutral">{t(SETTING_SOURCE_TEXT[setting.source])}</StatusBadge>
            <RowMenu label={t('admin.actionsFor', { name: title })}>
              {setting.source === 'dashboard' ? (
                <DropdownMenuItem onClick={() => setResetOpen(true)}>{t(resetText)}</DropdownMenuItem>
              ) : (
                <UnavailableItem reason={t(setting.source === 'file' ? 'admin.settings.alreadyFile' : 'admin.settings.alreadyDefault')}>
                  {t(resetText)}
                </UnavailableItem>
              )}
            </RowMenu>
          </>
        )}
      </PageHeader>

      {error !== null && (
        <AdminLoadError
          error={error}
          fallback="admin.providers.loadFailed"
          onRetry={() => {
            if (settings.error !== null) settings.reload()
            if (providers.error !== null) providers.reload()
          }}
        />
      )}
      {(setting === null || providers.data === null) && error === null && <AdminListSkeleton rows={4} />}

      {setting !== null && providers.data !== null && (
        <div className="flex flex-col gap-4">
          {EXTERNAL_SERVICES.map((service) => {
            const rule = setting.value.services[service] ?? DEFAULT_RULE
            return (
              <ServiceCard
                // A save elsewhere on the page leaves this card's unsaved changes alone; its own fresh value starts it over.
                key={`${service}-${JSON.stringify(rule)}`}
                service={service}
                rule={rule}
                providers={providers.data ?? []}
                reloadingProviders={providers.loading}
                onProvidersChanged={providers.reload}
                onSaved={setCurrent}
              />
            )
          })}
        </div>
      )}

      <ConfirmDialog
        open={resetOpen}
        title={t(setting?.fileSet ? 'admin.settings.resetToFileTitle' : 'admin.settings.resetToDefaultTitle', { setting: title })}
        confirm={t(resetText)}
        destructive={false}
        failed="admin.settings.resetFailed"
        onConfirm={reset}
        onClose={() => setResetOpen(false)}
      />
    </Page>
  )
}

/** The order the contract lists them in. */
const EXTERNAL_SERVICES: readonly ExternalService[] = ['google', 'microsoft', 'yahoo', 'icloud', 'fastmail', 'zoho', 'aol', 'gmx']

/** Names of companies and products: the same in every language. */
const SERVICE_NAME: Record<ExternalService, string> = {
  google: 'Google',
  microsoft: 'Microsoft',
  yahoo: 'Yahoo',
  icloud: 'iCloud',
  fastmail: 'Fastmail',
  zoho: 'Zoho',
  aol: 'AOL',
  gmx: 'GMX',
}

/** The addresses a service is known by, for recognising it at a glance; not the full list. */
const SERVICE_ADDRESSES: Record<ExternalService, string> = {
  google: 'gmail.com, googlemail.com',
  microsoft: 'outlook.com, hotmail.com, live.com, msn.com',
  yahoo: 'yahoo.com, ymail.com, rocketmail.com',
  icloud: 'icloud.com, me.com, mac.com',
  fastmail: 'fastmail.com, fastmail.fm',
  zoho: 'zoho.com, zohomail.com, zoho.eu',
  aol: 'aol.com, aim.com',
  gmx: 'gmx.com, gmx.net, gmx.de',
}

const DEFAULT_RULE: ExternalServiceRule = { enabled: true, signIn: { mode: 'all', domains: [] }, addAccount: true }

const SETTING_SOURCE_TEXT: Record<SettingSource, TranslationKey> = {
  dashboard: 'admin.source.dashboard',
  file: 'admin.source.file',
  default: 'admin.source.default',
}

function isSignInProvider(service: ExternalService): service is SignInProvider {
  return (SIGN_IN_PROVIDERS as readonly string[]).includes(service)
}

/**
 * One service: its name and addresses with an on/off switch, and while on, where its accounts may sign
 * in and whether they may be added. Google and Microsoft also carry their sign-in set-up. Saved on its
 * own; the others on the page are left as they were.
 */
function ServiceCard({
  service,
  rule,
  providers,
  reloadingProviders,
  onProvidersChanged,
  onSaved,
}: {
  service: ExternalService
  rule: ExternalServiceRule
  providers: readonly AdminProvider[]
  reloadingProviders: boolean
  onProvidersChanged: () => void
  onSaved: (setting: Setting<ExternalAccountsSetting>) => void
}) {
  const t = useT()
  const id = useId()
  const domains = useDomains()
  const offlineReason = useOfflineReason()
  const name = SERVICE_NAME[service]
  const [value, setValue] = useState<ExternalServiceRule>(rule)
  const { save, busy, error, field } = useSettingSave('externalAccounts', name, onSaved)
  const dirty = JSON.stringify(value) !== JSON.stringify(rule)

  const domainChoices = [...new Set([...(domains.data ?? []).map((item) => item.domain), ...value.signIn.domains])].sort()
  const noDomains = domainChoices.length === 0
  const some = value.signIn.mode === 'some'
  const needsDomain = value.enabled && some && value.signIn.domains.length === 0
  // A refusal naming this service's domains is said under the picker; anything else under the card.
  const domainsRefused = error !== null && field !== null && field.startsWith(`services.${service}.signIn`)

  let saveReason: string | undefined = offlineReason ?? undefined
  if (saveReason === undefined && !dirty) saveReason = t('admin.settings.noChanges')
  else if (saveReason === undefined && needsDomain) saveReason = t('admin.external.chooseDomain')

  function handleSave() {
    const services: Partial<Record<ExternalService, ExternalServiceRule>> = {}
    services[service] = value
    void save({ services })
  }

  const provider = isSignInProvider(service) ? service : null
  const providerSettings = provider === null ? undefined : providers.find((item) => item.provider === provider)

  return (
    <section aria-labelledby={`${id}-title`}>
      <Card>
        <CardHeader className="flex flex-row items-start gap-3">
          <div className="flex min-w-0 flex-1 flex-col gap-0.5">
            <CardTitle className="text-lg font-semibold tracking-tight">
              <h2 id={`${id}-title`}>{name}</h2>
            </CardTitle>
            <p className="text-xs text-muted-foreground">
              <span dir="ltr">{SERVICE_ADDRESSES[service]}</span>
            </p>
          </div>
          <Switch
            className="mt-1"
            aria-label={t('admin.external.enabled', { service: name })}
            checked={value.enabled}
            disabled={busy}
            onCheckedChange={(enabled: boolean) => setValue({ ...value, enabled })}
          />
        </CardHeader>
        <CardContent className="flex flex-col gap-5">
          {provider !== null &&
            (providerSettings === undefined ? (
              <ProviderUnavailable provider={provider} />
            ) : (
              <ProviderCard settings={providerSettings} reloading={reloadingProviders} onChanged={onProvidersChanged} />
            ))}

          {value.enabled ? (
            <>
              <div className="flex flex-col gap-2">
                <span id={`${id}-sign-in`} className="text-sm font-medium">
                  {t('admin.external.signIn')}
                </span>
                <Segmented
                  labelledBy={`${id}-sign-in`}
                  describedBy={noDomains && !some ? `${id}-no-domains` : undefined}
                  value={value.signIn.mode}
                  disabled={busy}
                  stack
                  options={[
                    { value: 'all', label: t('admin.external.signIn.all') },
                    { value: 'some', label: t('admin.external.signIn.some'), disabled: noDomains && !some },
                    { value: 'none', label: t('admin.external.signIn.none') },
                  ]}
                  onChange={(mode: ExternalSignInMode) => setValue({ ...value, signIn: { ...value.signIn, mode } })}
                />
                {noDomains && !some && (
                  <p id={`${id}-no-domains`} className="text-xs text-muted-foreground">
                    {t('admin.external.noDomains')}
                  </p>
                )}
                {some && (
                  <ChipPicker
                    id={`${id}-domains`}
                    label={t('admin.external.domains')}
                    values={value.signIn.domains}
                    choices={domainChoices}
                    error={domainsRefused ? error : null}
                    disabled={busy}
                    onChange={(next) => setValue({ ...value, signIn: { ...value.signIn, domains: next } })}
                  />
                )}
              </div>
              <div className="flex items-center gap-3 pointer-coarse:min-h-11">
                <Switch
                  id={`${id}-add`}
                  checked={value.addAccount}
                  disabled={busy}
                  onCheckedChange={(addAccount: boolean) => setValue({ ...value, addAccount })}
                />
                <Label htmlFor={`${id}-add`} className="pointer-coarse:min-h-11 pointer-coarse:flex-1">
                  {t('admin.external.addAccount')}
                </Label>
              </div>
            </>
          ) : (
            <p className="text-sm text-muted-foreground">{t('admin.external.off')}</p>
          )}

          {error !== null && !domainsRefused && <Notice tone="danger">{error}</Notice>}
          <div className="flex flex-wrap items-center gap-2">
            <UnavailableIf reason={saveReason}>
              <Button type="button" disabled={busy} onClick={handleSave}>
                {busy ? t('admin.saving') : t('admin.save')}
              </Button>
            </UnavailableIf>
          </div>
        </CardContent>
      </Card>
    </section>
  )
}

/** Google or Microsoft sign-in on a server that doesn't offer it: Set up shown, disabled, with why. */
function ProviderUnavailable({ provider }: { provider: SignInProvider }) {
  const t = useT()
  const id = useId()
  const name = t(PROVIDER_NAME[provider])
  return (
    <div className="flex flex-wrap items-center gap-x-3 gap-y-2 rounded-lg border p-3">
      <h3 className="text-sm font-semibold">{t('admin.external.providerTitle', { provider: name })}</h3>
      <StatusBadge tone="neutral">{t('admin.source.none')}</StatusBadge>
      <span className="ms-auto flex items-center gap-2">
        <span id={`${id}-unavailable`} className="text-xs text-muted-foreground">
          {t('admin.providers.unavailable')}
        </span>
        <Button type="button" variant="outline" size="sm" disabled aria-describedby={`${id}-unavailable`}>
          {t('admin.providers.setUp')}
        </Button>
      </span>
    </div>
  )
}

/** Redirect addresses on this machine only mean something while developing; a live install shows its public one. */
function shownRedirects(uris: string[]): string[] {
  if (!import.meta.env.PROD) return uris
  const isLocal = (uri: string) => {
    try {
      const host = new URL(uri).hostname
      return host === 'localhost' || host.endsWith('.localhost') || host === '127.0.0.1' || host === '[::1]'
    } catch (err) {
      console.warn('Not a redirect address', uri, err)
      return false
    }
  }
  const outside = uris.filter((uri) => !isLocal(uri))
  return outside.length > 0 ? outside : uris
}

/** How a Microsoft app gets registered: the one command, or by hand in the admin center. */
type RegisterMode = 'command' | 'hand'

interface GuideStep {
  id: string
  title: TranslationKey
  body: ReactNode
  optional?: boolean
  /** The id of the field to focus when the step opens. */
  focusOnOpen?: string
}

function ProviderCard({ settings, reloading, onChanged }: { settings: AdminProvider; reloading: boolean; onChanged: () => void }) {
  const t = useT()
  const id = useId()
  const notify = useNotify()
  const copy = useCopyText()
  const offlineReason = useOfflineReason()
  const microsoft = settings.provider === 'microsoft'
  const name = t(PROVIDER_NAME[settings.provider])

  const storedTenant = settings.tenant ?? 'common'
  const [clientId, setClientId] = useState(settings.clientId ?? '')
  const [secret, setSecret] = useState('')
  const [replacing, setReplacing] = useState(settings.secretSetAt === null)
  const [tenantChoice, setTenantChoice] = useState<TenantChoice>(
    storedTenant === 'common' || storedTenant === 'organizations' ? storedTenant : 'id',
  )
  const [tenantId, setTenantId] = useState(storedTenant === 'common' || storedTenant === 'organizations' ? '' : storedTenant)
  const [busy, setBusy] = useState<'test' | 'save' | null>(null)
  const [problem, setProblem] = useState<FieldProblem | null>(null)
  // The app's directory, needed to test with a shared tenant; never stored, so it starts empty.
  const [directoryId, setDirectoryId] = useState('')
  const [formError, setFormError] = useState<string | null>(null)
  const [tested, setTested] = useState(false)
  // The last Test or Save found a problem: Save then says to fix it, not just to test.
  const [failed, setFailed] = useState(false)
  // Check was pressed on the one-command path's last step: its result shows once the list reloads.
  const [checked, setChecked] = useState(false)
  const [removeOpen, setRemoveOpen] = useState(false)
  const [mode, setMode] = useState<RegisterMode>('hand')
  const [marks, setMarks] = useState<WizardMarks>({})
  // The wizard's step; it stays while the dialog closes, so the dialog doesn't empty as it goes.
  const [stepId, setStepId] = useState<string>('start')
  const [dialogOpen, setDialogOpen] = useState(false)
  // A step was moved to by the person, not by opening: closing then asks first.
  const [moved, setMoved] = useState(false)
  // Whether it was opened to set up or to change; kept while it is open, though saving sets it up.
  const [changing, setChanging] = useState(false)

  const hasStoredSecret = settings.secretSetAt !== null
  const typedSecret = replacing ? secret : ''
  const missingSecret = !hasStoredSecret && secret === ''
  const tenant = microsoft ? (tenantChoice === 'id' ? tenantId.trim() : tenantChoice) : null
  // Microsoft can only test an app inside one directory, so a shared tenant needs the app's own.
  const needsDirectory = microsoft && tenantChoice !== 'id'
  const missingDirectory = needsDirectory && directoryId.trim() === ''
  const cantTest = missingSecret || missingDirectory

  function body(): ProviderSettings {
    return {
      clientId: clientId.trim(),
      tenant,
      ...(typedSecret !== '' ? { secret: typedSecret } : {}),
      ...(needsDirectory ? { directoryId: directoryId.trim() } : {}),
    }
  }

  /** A request refused before testing names the directory field: shown on it. */
  function directoryRefused(err: unknown): boolean {
    if (!(err instanceof ApiError) || err.status !== 400 || err.field !== 'directoryId') return false
    setFailed(true)
    setProblem('directoryId')
    return true
  }

  function changed() {
    setProblem(null)
    setFormError(null)
    setTested(false)
    setFailed(false)
  }

  function showProblem(next: ProviderProblem | null | undefined) {
    setFailed(true)
    if (next === 'client_id' || next === 'secret') setProblem(next)
    else if (next === 'unreachable') setFormError(t('admin.providers.unreachable', { provider: name }))
    else setFormError(t('admin.providers.testFailed'))
  }

  async function handleTest() {
    changed()
    setBusy('test')
    try {
      const result = await testProvider(settings.provider, body())
      if (result.ok) setTested(true)
      else showProblem(result.problem)
    } catch (err) {
      if (directoryRefused(err)) return
      setFailed(true)
      setFormError(adminErrorText(err, 'admin.providers.testFailed'))
    } finally {
      setBusy(null)
    }
  }

  /** Enter in a field runs whichever comes next: Test until it passes, then Save. */
  function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (busy !== null) return
    if (tested) void handleSave()
    else if (!cantTest) void handleTest()
  }

  async function handleSave() {
    const startedAt = Date.now()
    changed()
    setBusy('save')
    try {
      await putProvider(settings.provider, body())
      notify({ tone: 'success', text: t('admin.providers.saved', { provider: name }), startedAt })
      setMarks((previous) => ({ ...previous, save: 'done' }))
      setStepId('approval')
      onChanged()
    } catch (err) {
      if (err instanceof ApiError && err.code === 'provider_test_failed') showProblem(err.problem)
      else if (!directoryRefused(err)) {
        setFailed(true)
        setFormError(adminErrorText(err, 'admin.providers.saveFailed'))
      }
    } finally {
      setBusy(null)
    }
  }

  async function handleRemove() {
    const startedAt = Date.now()
    setRemoveOpen(false)
    try {
      await deleteProvider(settings.provider)
      onChanged()
    } catch (err) {
      notify({ tone: 'danger', text: adminErrorText(err, 'admin.providers.removeFailed'), startedAt })
    }
  }

  const tenantChoices: Array<{ value: TenantChoice; label: string }> = [
    { value: 'common', label: t('admin.providers.tenantCommon') },
    { value: 'organizations', label: t('admin.providers.tenantOrganizations') },
    { value: 'id', label: t('admin.providers.tenantId') },
  ]
  const fromDashboard = settings.source === 'dashboard'
  const sourceBadge = (
    <StatusBadge tone={settings.configured ? 'good' : 'neutral'}>
      {settings.configured ? t('admin.providers.isSetUp') : t(SOURCE_TEXT[settings.source])}
    </StatusBadge>
  )

  const typedClientId = clientId.trim()
  const note = typedClientId === '' ? null : adminNote(settings.provider, typedClientId, tenant, t)
  const storedNote = settings.clientId === null ? null : adminNote(settings.provider, settings.clientId, settings.tenant, t)

  const consoleLink = (
    <a
      href={settings.consoleUrl}
      target="_blank"
      rel="noopener noreferrer"
      className={buttonVariants({ variant: 'outline', size: 'sm', className: 'self-start' })}
    >
      {t('admin.providers.openConsole', { provider: name })}
      <ExternalLinkIcon data-icon="inline-end" className="rtl:-scale-x-100" />
    </a>
  )
  const redirects = (
    <ul aria-label={t('admin.providers.redirects')} className="flex flex-col gap-1">
      {shownRedirects(settings.redirectUris).map((uri) => (
        <li key={uri} className="flex items-start gap-1 rounded-md bg-muted/60 py-1 ps-2.5 pe-1">
          <code dir="ltr" className="min-w-0 flex-1 py-1 font-mono text-xs break-all">
            {uri}
          </code>
          <Button
            type="button"
            variant="ghost"
            size="icon-sm"
            className="shrink-0"
            aria-label={t('admin.providers.copyRedirect')}
            onClick={() => void copy(uri)}
          >
            <CopyIcon />
          </Button>
        </li>
      ))}
    </ul>
  )
  const say = (key: TranslationKey) => <Say text={t(key)} />
  const copyValue = (value: string) => t('admin.providers.copyValue', { value })
  const origins = webmailOrigins(shownRedirects(settings.redirectUris))
  const command = `imapio run --rm microsoft ${origins.length > 0 ? origins.join(' ') : 'https://mail.example.com'}`

  const already = (
    <Button type="button" variant="secondary" size="sm" className="self-start" onClick={() => jumpToSave()}>
      {t('admin.providers.already')}
      <ArrowRightIcon data-icon="inline-end" className="rtl:-scale-x-100" />
    </Button>
  )

  // What the list says after Check on the one-command path, once it has reloaded.
  let checkResult: ReactNode = null
  if (checked && reloading) {
    checkResult = (
      <p role="status" className="text-sm text-muted-foreground">
        {t('admin.providers.checking')}
      </p>
    )
  } else if (checked && settings.configured) {
    checkResult = (
      <Notice tone="success">{settings.source === 'file' ? t('admin.providers.setUpFromFile') : t('admin.providers.isSetUp')}</Notice>
    )
  } else if (checked) {
    checkResult = <Notice tone="warning">{t('admin.providers.notSetUpYet')}</Notice>
  }

  /** The steps before pasting, for Microsoft's way of registering `how`; Google has one way. */
  function guideFor(how: RegisterMode): GuideStep[] {
    if (!microsoft) {
      return [
        { id: 'start', title: 'admin.providers.g.project.title', body: <>{say('admin.providers.g.project.body')}{consoleLink}{already}</> },
        { id: 'gmail', title: 'admin.providers.g.gmail.title', body: <>{say('admin.providers.g.gmail.body')}{consoleLink}</> },
        { id: 'branding', title: 'admin.providers.g.branding.title', body: <>{say('admin.providers.g.branding.body')}{consoleLink}</> },
        {
          id: 'audience',
          title: 'admin.providers.g.audience.title',
          body: (
            <>
              {say('admin.providers.g.audience.body')}
              <Choices items={[t('admin.providers.g.audience.internal'), t('admin.providers.g.audience.external')]} />
              {say('admin.providers.g.audience.trust')}
              <Disclosure label={t('admin.providers.g.audience.publishing')}>{say('admin.providers.g.audience.publish')}</Disclosure>
              {consoleLink}
            </>
          ),
        },
        {
          id: 'scopes',
          title: 'admin.providers.g.scopes.title',
          body: (
            <>
              {say('admin.providers.g.scopes.body')}
              <CopyList label={t('admin.providers.g.scopes.title')} values={GOOGLE_SCOPES} copyLabel={copyValue} />
              {consoleLink}
            </>
          ),
        },
        { id: 'client', title: 'admin.providers.g.client.title', body: <>{say('admin.providers.g.client.body')}{redirects}{consoleLink}</> },
      ]
    }
    const start: GuideStep = {
      id: 'start',
      title: 'admin.providers.ms.how.title',
      body: (
        <>
          <Segmented
            label={t('admin.providers.ms.how.title')}
            value={mode}
            options={[
              { value: 'command', label: t('admin.providers.ms.how.command') },
              { value: 'hand', label: t('admin.providers.ms.how.hand') },
            ]}
            onChange={setMode}
          />
          <Choices items={[t('admin.providers.ms.how.commandNeeds'), t('admin.providers.ms.how.handNeeds')]} />
          {already}
        </>
      ),
    }
    if (how === 'command') {
      return [
        start,
        {
          id: 'command',
          title: 'admin.providers.ms.quick.title',
          body: (
            <>
              {say('admin.providers.ms.quick.body')}
              <CopyList label={t('admin.providers.ms.quick.title')} values={[command]} copyLabel={() => t('admin.providers.copyCommand')} />
            </>
          ),
        },
        {
          id: 'restart',
          title: 'admin.providers.ms.restart.title',
          body: (
            <>
              {say('admin.providers.ms.restart.body')}
              {checkResult}
            </>
          ),
        },
      ]
    }
    return [
      start,
      { id: 'register', title: 'admin.providers.ms.register.title', body: <>{say('admin.providers.ms.register.body')}{consoleLink}</> },
      {
        id: 'accounts',
        title: 'admin.providers.ms.accounts.title',
        body: (
          <>
            {say('admin.providers.ms.accounts.body')}
            <Choices items={[t('admin.providers.ms.accounts.single'), t('admin.providers.ms.accounts.any'), t('admin.providers.ms.accounts.personal')]} />
            {consoleLink}
          </>
        ),
      },
      { id: 'redirects', title: 'admin.providers.ms.redirects.title', body: <>{say('admin.providers.ms.redirects.body')}{redirects}{consoleLink}</> },
      { id: 'secret', title: 'admin.providers.ms.secret.title', body: <>{say('admin.providers.ms.secret.body')}{consoleLink}</> },
      {
        id: 'permissions',
        title: 'admin.providers.ms.permissions.title',
        body: (
          <>
            {say('admin.providers.ms.permissions.body')}
            <CopyList label={t('admin.providers.ms.permissions.title')} values={MICROSOFT_PERMISSIONS} copyLabel={copyValue} />
            {consoleLink}
          </>
        ),
      },
      { id: 'clientId', title: 'admin.providers.ms.clientId.title', body: <>{say('admin.providers.ms.clientId.body')}{consoleLink}</> },
    ]
  }

  // The one command writes the settings to the server file itself, so that path has no paste step.
  const pastes = !(microsoft && mode === 'command')
  const guide = guideFor(mode)
  const approvalNote = pastes ? note : storedNote

  // A failed Test or Save, in plain words: the field it names is marked too.
  let problemText: string | null = formError
  if (problem === 'client_id') problemText = t('admin.providers.wrongClientId', { provider: name })
  else if (problem === 'secret') problemText = t('admin.providers.wrongSecret', { provider: name })
  else if (problem === 'directoryId') problemText = t('admin.providers.wrongDirectory')

  const pasteStep: GuideStep = {
    id: 'save',
    title: 'admin.providers.step.save',
    focusOnOpen: `${id}-client`,
    body: (
      <>
        <div className="flex flex-col gap-1.5">
          <Label htmlFor={`${id}-client`}>{t('admin.providers.clientId')}</Label>
          <Input
            id={`${id}-client`}
            required
            autoComplete="off"
            spellCheck={false}
            dir="ltr"
            className="font-mono"
            value={clientId}
            aria-invalid={problem === 'client_id'}
            aria-describedby={problem === 'client_id' ? `${id}-problem` : undefined}
            onChange={(event) => {
              setClientId(event.target.value)
              changed()
            }}
          />
        </div>

        <div className="flex flex-col gap-1.5">
          <Label htmlFor={`${id}-secret`}>{t('admin.providers.secret')}</Label>
          {replacing ? (
            <div className="flex gap-2">
              <Input
                id={`${id}-secret`}
                type="password"
                required={!hasStoredSecret}
                autoComplete="off"
                spellCheck={false}
                dir="ltr"
                className="min-w-0 flex-1 font-mono"
                value={secret}
                aria-invalid={problem === 'secret'}
                aria-describedby={problem === 'secret' ? `${id}-problem` : undefined}
                onChange={(event) => {
                  setSecret(event.target.value)
                  changed()
                }}
              />
              {hasStoredSecret && (
                <Button
                  type="button"
                  variant="ghost"
                  onClick={() => {
                    setReplacing(false)
                    setSecret('')
                    changed()
                  }}
                >
                  {t('common.cancel')}
                </Button>
              )}
            </div>
          ) : (
            <div className="flex items-center gap-3">
              <span id={`${id}-secret`} className="flex-1 text-sm text-muted-foreground">
                {t('admin.providers.setOn', { date: formatFullDate(settings.secretSetAt ?? '') })}
              </span>
              <Button
                type="button"
                variant="outline"
                size="sm"
                onClick={() => {
                  setReplacing(true)
                  changed()
                }}
              >
                {t('admin.providers.replace')}
              </Button>
            </div>
          )}
        </div>

        {microsoft && (
          <div className="flex flex-col gap-1.5">
            <Label htmlFor={`${id}-tenant`}>{t('admin.providers.tenant')}</Label>
            <Select
              value={tenantChoice}
              onValueChange={(value) => {
                if (value === 'common' || value === 'organizations' || value === 'id') {
                  setTenantChoice(value)
                  changed()
                }
              }}
              items={tenantChoices}
            >
              <SelectTrigger id={`${id}-tenant`} className="w-full">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {tenantChoices.map((choice) => (
                  <SelectItem key={choice.value} value={choice.value}>
                    {choice.label}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
            {tenantChoice === 'id' && (
              <Input
                required
                aria-label={t('admin.providers.tenantId')}
                autoComplete="off"
                spellCheck={false}
                dir="ltr"
                className="font-mono"
                value={tenantId}
                onChange={(event) => {
                  setTenantId(event.target.value)
                  changed()
                }}
              />
            )}
          </div>
        )}
        {needsDirectory && (
          <div className="flex flex-col gap-1.5">
            <Label htmlFor={`${id}-directory`}>{t('admin.providers.directoryId')}</Label>
            <Input
              id={`${id}-directory`}
              required
              autoComplete="off"
              spellCheck={false}
              dir="ltr"
              className="font-mono"
              value={directoryId}
              aria-invalid={problem === 'directoryId'}
              aria-describedby={problem === 'directoryId' ? `${id}-directory-hint ${id}-problem` : `${id}-directory-hint`}
              onChange={(event) => {
                setDirectoryId(event.target.value)
                changed()
              }}
            />
            <p id={`${id}-directory-hint`} className="text-xs text-muted-foreground">
              {t('admin.providers.directoryHint')}
            </p>
          </div>
        )}
        {problemText !== null && (
          <Notice tone="danger" id={`${id}-problem`}>
            {problemText}
          </Notice>
        )}
        {tested && (
          <p role="status" className="text-sm text-success">
            {t('admin.providers.works')}
          </p>
        )}
      </>
    ),
  }

  const steps: GuideStep[] = [
    ...guide,
    ...(pastes ? [pasteStep] : []),
    {
      id: 'approval',
      title: 'admin.providers.step.approval',
      optional: true,
      body: (
        <>
          {say(microsoft ? 'admin.providers.approval.microsoft' : 'admin.providers.approval.google')}
          {approvalNote === null ? (
            <p className="text-sm text-muted-foreground">{t('admin.providers.noteNeedsId')}</p>
          ) : (
            <AdminNote text={approvalNote} />
          )}
        </>
      ),
    },
  ]
  const current = Math.max(0, steps.findIndex((step) => step.id === stepId))
  const step = steps[current]

  function go(index: number) {
    const next = steps[index]
    if (next === undefined) return
    setStepId(next.id)
    setMoved(true)
  }

  function mark(id: string, how: 'done' | 'skipped') {
    setMarks((previous) => ({ ...previous, [id]: how }))
  }

  /**
   * Straight to pasting what is already there; the steps jumped over are marked skipped, not done.
   * Pasting is on the by-hand path, so Microsoft switches to it.
   */
  function jumpToSave() {
    const before = guideFor('hand')
    setMode('hand')
    setMarks((previous) => {
      const next = { ...previous }
      for (const item of before) if (next[item.id] === undefined) next[item.id] = 'skipped'
      return next
    })
    setStepId('save')
    setMoved(true)
  }

  /** Opens the wizard at `at`, the fields as the provider now stands. */
  function openWizard(at: string) {
    const stored = settings.tenant ?? 'common'
    setClientId(settings.clientId ?? '')
    setSecret('')
    setDirectoryId('')
    setReplacing(settings.secretSetAt === null)
    setTenantChoice(stored === 'common' || stored === 'organizations' ? stored : 'id')
    setTenantId(stored === 'common' || stored === 'organizations' ? '' : stored)
    setProblem(null)
    setFormError(null)
    setTested(false)
    setFailed(false)
    setChecked(false)
    setMarks({})
    setMoved(false)
    // Changing opens at the paste step, which only the by-hand path has.
    if (at === 'save') setMode('hand')
    setStepId(at)
    setChanging(settings.configured)
    setDialogOpen(true)
  }

  function finish() {
    setDialogOpen(false)
  }

  const typedChanged =
    clientId.trim() !== (settings.clientId ?? '') || secret !== '' || directoryId !== '' || (microsoft && tenant !== (settings.tenant ?? 'common'))
  const dirty = stepId !== 'approval' && (moved || typedChanged)

  // Why Test or Save can't be used yet, said once under both.
  let waitReason: string | null = null
  if (missingSecret) waitReason = t('admin.providers.enterSecret')
  else if (missingDirectory) waitReason = t('admin.providers.enterDirectory')
  else if (!tested) waitReason = failed ? t('admin.providers.fixAndRetest') : t('admin.providers.testFirst')

  let forward: ReactNode = null
  if (step?.id === 'save') {
    // Whichever comes next is the form's submit button, so Enter in a field runs it.
    forward = (
      <>
        <UnavailableIf reason={offlineReason}>
          <Button
            type={tested ? 'button' : 'submit'}
            variant="outline"
            disabled={busy !== null || cantTest}
            aria-describedby={cantTest ? `${id}-wait-reason` : undefined}
            onClick={tested ? () => void handleTest() : undefined}
          >
            {busy === 'test' ? t('admin.providers.testing') : t('admin.providers.test')}
          </Button>
        </UnavailableIf>
        <UnavailableIf reason={offlineReason}>
          <Button
            type={tested ? 'submit' : 'button'}
            disabled={busy !== null || !tested}
            aria-describedby={tested ? undefined : `${id}-wait-reason`}
          >
            {busy === 'save' ? t('admin.saving') : t('admin.save')}
          </Button>
        </UnavailableIf>
      </>
    )
  } else if (step?.id === 'restart' && !(checked && !reloading && settings.configured)) {
    forward = (
      <Button
        type="button"
        disabled={checked && reloading}
        onClick={() => {
          setChecked(true)
          onChanged()
        }}
      >
        {t('admin.providers.check')}
      </Button>
    )
  } else if (step?.id === 'approval') {
    forward = (
      <Button type="button" onClick={finish}>
        {t('admin.providers.done')}
      </Button>
    )
  } else if (step !== undefined) {
    forward = (
      <Button
        type="button"
        onClick={() => {
          mark(step.id, 'done')
          go(current + 1)
        }}
      >
        {t('admin.providers.next')}
      </Button>
    )
  }

  const wizard =
    step === undefined ? null : (
      <Wizard
        label={t('admin.providers.stepsOf', { provider: name })}
        steps={steps.map((item) => ({ id: item.id, label: t(item.title), optional: item.optional, focusOnOpen: item.focusOnOpen }))}
        current={current}
        marks={marks}
        onSelect={go}
        onSubmit={handleSubmit}
        actions={
          <div className="flex flex-col gap-2">
            <WizardActions
              onBack={current > 0 ? () => go(current - 1) : undefined}
              onSkip={step.optional ? () => (step.id === 'approval' ? finish() : (mark(step.id, 'skipped'), go(current + 1))) : undefined}
            >
              {forward}
            </WizardActions>
            {step.id === 'save' && waitReason !== null && (
              <p id={`${id}-wait-reason`} className="text-end text-xs text-muted-foreground">
                {waitReason}
              </p>
            )}
          </div>
        }
      >
        {step.body}
      </Wizard>
    )

  const remove = (
    <span className="flex items-center gap-2">
      {!fromDashboard && (
        <span id={`${id}-remove-reason`} className="text-xs text-muted-foreground">
          {settings.source === 'none' ? t('admin.providers.nothingSet') : t('admin.providers.fromFile')}
        </span>
      )}
      <Button
        type="button"
        variant="ghost"
        className="text-destructive hover:bg-destructive/10 hover:text-destructive"
        disabled={!fromDashboard}
        aria-describedby={fromDashboard ? undefined : `${id}-remove-reason`}
        onClick={() => setRemoveOpen(true)}
      >
        {t('admin.removeEllipsis')}
      </Button>
    </span>
  )

  const nothingSet = settings.clientId === null && !settings.configured
  // Without it set up, Google accounts still sign in with an app password; Microsoft's don't at all.
  const notSetUpText = microsoft ? t('admin.external.microsoftNeedsSetUp') : t('admin.external.googleAppPasswords')

  return (
    <div className="flex flex-col gap-2 rounded-lg border p-3">
      <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
        <h3 className="text-sm font-semibold">{t('admin.external.providerTitle', { provider: name })}</h3>
        {sourceBadge}
        <span className="ms-auto flex flex-wrap items-center gap-2">
          {!nothingSet && remove}
          <Button type="button" variant="outline" size="sm" onClick={() => openWizard(settings.configured ? 'save' : 'start')}>
            {settings.configured ? t('admin.providers.change') : t('admin.providers.setUp')}
          </Button>
        </span>
      </div>
      {!settings.configured && <p className={microsoft ? 'text-xs text-warning' : 'text-xs text-muted-foreground'}>{notSetUpText}</p>}
      {!nothingSet && (
        <Disclosure label={t('admin.external.details')}>
          <div className="flex flex-col gap-4">
            <Facts
              items={[
                { label: t('admin.providers.clientId'), value: <code dir="ltr" className="font-mono text-xs break-all">{settings.clientId ?? '–'}</code> },
                {
                  label: t('admin.providers.secret'),
                  value: settings.secretSetAt === null ? '–' : t('admin.providers.setOn', { date: formatFullDate(settings.secretSetAt) }),
                },
                ...(microsoft ? [{ label: t('admin.providers.tenant'), value: settings.tenant ?? '–' }] : []),
                { label: t('admin.providers.source'), value: t(SOURCE_TEXT[settings.source]) },
              ]}
            />
            {settings.configured && storedNote !== null && (
              <div className="flex flex-col gap-1.5">
                <h4 className="text-sm font-semibold">{t('admin.providers.step.approval')}</h4>
                <Say text={microsoft ? t('admin.providers.approval.microsoft') : t('admin.providers.approval.google')} />
                <AdminNote text={storedNote} />
              </div>
            )}
          </div>
        </Disclosure>
      )}

      <WizardDialog
        open={dialogOpen}
        title={changing ? t('admin.providers.changeTitle', { provider: name }) : t('admin.providers.setUpTitle', { provider: name })}
        dirty={dirty}
        discardTitle={t('admin.providers.discard')}
        onClose={finish}
      >
        {wizard}
      </WizardDialog>

      <AlertDialog open={removeOpen} onOpenChange={setRemoveOpen}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t('admin.providers.removeTitle', { provider: name })}</AlertDialogTitle>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t('common.cancel')}</AlertDialogCancel>
            <AlertDialogAction variant="destructive" onClick={() => void handleRemove()}>
              {t('admin.remove')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  )
}
