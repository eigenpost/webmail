/**
 * The admin app's Sign-in providers page: Google and Microsoft sign-in set up from here, as numbered
 * steps: open the provider's console, copy the redirect addresses into it, paste the client id and
 * secret (and Microsoft's tenant) back, test, then save. Save waits for a passing test; a refused id or
 * secret is named on its field. The last step is a note to copy for each client's IT administrator, who
 * allows the app in their organization. A provider set up shows how it stands, the note, and the steps
 * folded under Change. The secret is write-only: once set, the card says when, with Replace. Every button
 * that can't be used says why beside it.
 */
import { useId, useState, type FormEvent, type ReactNode } from 'react'
import { CopyIcon, ExternalLinkIcon } from 'lucide-react'
import { AdminListSkeleton, AdminLoadError, CopyButton, Disclosure, Facts, Page, PageHeader, Segmented, StatusBadge } from '@/sections/admin-shared'
import { Wizard, WizardActions, type WizardMarks } from '@/wizard'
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
import { Input } from '@imapio/ui/components/input'
import { Label } from '@imapio/ui/components/label'
import { Notice } from '@imapio/ui/components/notice'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@imapio/ui/components/select'
import { UnavailableIf } from '@imapio/ui/components/unavailable'
import { useOfflineReason } from '@/offline'
import { useNotify } from '@imapio/ui/lib/notify'
import { useCopyText } from '@imapio/ui/hooks/use-copy-text'
import { adminErrorText, useAdminLoad } from '@/use-admin'
import { ApiError, deleteProvider, listProviders, putProvider, testProvider } from '@imapio/api'
import type { AdminProvider, AdminSettingSource, ProviderProblem, ProviderSettings, SignInProvider } from '@imapio/api/types'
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
  const { data, error, reload } = useAdminLoad(listProviders)
  // The provider just saved: its card opens again at the approval step once the list is back.
  const [justSaved, setJustSaved] = useState<SignInProvider | null>(null)

  return (
    <Page width="form">
      <PageHeader title={t('admin.section.providers')} />

      {error !== null && <AdminLoadError error={error} fallback="admin.providers.loadFailed" onRetry={reload} />}
      {data === null && error === null && <AdminListSkeleton rows={2} />}

      {data !== null && (
        <div className="flex flex-col gap-4">
          {SIGN_IN_PROVIDERS.map((provider) => {
            const settings = data.find((item) => item.provider === provider)
            if (settings === undefined) {
              return (
                <Card key={provider}>
                  <CardHeader className="flex flex-row flex-wrap items-center gap-x-3 gap-y-1">
                    <CardTitle>
                      <h2>{t(PROVIDER_NAME[provider])}</h2>
                    </CardTitle>
                    <StatusBadge tone="neutral">{t('admin.source.none')}</StatusBadge>
                    <span className="ms-auto flex items-center gap-2">
                      <span id={`${provider}-unavailable`} className="text-xs text-muted-foreground">
                        {t('admin.providers.unavailable')}
                      </span>
                      <Button type="button" variant="outline" size="sm" disabled aria-describedby={`${provider}-unavailable`}>
                        {t('admin.providers.setUp')}
                      </Button>
                    </span>
                  </CardHeader>
                </Card>
              )
            }
            return (
              <ProviderCard
                key={`${provider}-${JSON.stringify(settings)}`}
                settings={settings}
                justSaved={justSaved === provider}
                onSaved={() => {
                  setJustSaved(provider)
                  reload()
                }}
                onFinished={() => setJustSaved(null)}
                onChanged={reload}
              />
            )
          })}
        </div>
      )}
    </Page>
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
}

function ProviderCard({
  settings,
  justSaved,
  onSaved,
  onFinished,
  onChanged,
}: {
  settings: AdminProvider
  /** Saved a moment ago: the card opens at the approval step. */
  justSaved: boolean
  onSaved: () => void
  onFinished: () => void
  onChanged: () => void
}) {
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
  const [problem, setProblem] = useState<ProviderProblem | null>(null)
  const [formError, setFormError] = useState<string | null>(null)
  const [tested, setTested] = useState(false)
  const [removeOpen, setRemoveOpen] = useState(false)
  // Not set up anywhere: one line with Set up until asked for. Set up elsewhere: its facts, with Change.
  const unset = settings.source === 'none' && !settings.configured
  const [mode, setMode] = useState<RegisterMode>('hand')
  const [marks, setMarks] = useState<WizardMarks>({})
  const [stepId, setStepId] = useState<string | null>(justSaved ? 'approval' : settings.configured || unset ? null : 'start')

  const hasStoredSecret = settings.secretSetAt !== null
  const typedSecret = replacing ? secret : ''
  const missingSecret = !hasStoredSecret && secret === ''
  const tenant = microsoft ? (tenantChoice === 'id' ? tenantId.trim() : tenantChoice) : null

  function body(): ProviderSettings {
    return { clientId: clientId.trim(), tenant, ...(typedSecret !== '' ? { secret: typedSecret } : {}) }
  }

  function changed() {
    setProblem(null)
    setFormError(null)
    setTested(false)
  }

  function showProblem(next: ProviderProblem | null | undefined) {
    if (next === 'client_id' || next === 'secret') setProblem(next)
    else setFormError(t('admin.providers.unreachable', { provider: name }))
  }

  async function handleTest() {
    changed()
    setBusy('test')
    try {
      const result = await testProvider(settings.provider, body())
      if (result.ok) setTested(true)
      else showProblem(result.problem)
    } catch (err) {
      setFormError(adminErrorText(err, 'admin.providers.testFailed'))
    } finally {
      setBusy(null)
    }
  }

  async function handleSave(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const startedAt = Date.now()
    changed()
    setBusy('save')
    try {
      await putProvider(settings.provider, body())
      notify({ tone: 'success', text: t('admin.providers.saved', { provider: name }), startedAt })
      setMarks((previous) => ({ ...previous, save: 'done' }))
      setStepId('approval')
      onSaved()
    } catch (err) {
      if (err instanceof ApiError && err.code === 'provider_test_failed') showProblem(err.problem)
      else setFormError(adminErrorText(err, 'admin.providers.saveFailed'))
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
    <Button type="button" variant="link" className="h-auto self-start p-0" onClick={() => jumpToSave()}>
      {t('admin.providers.already')}
    </Button>
  )

  // Each step's title and what it holds, in order.
  const guide: GuideStep[] = microsoft
    ? [
        {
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
              {already}
            </>
          ),
        },
        ...(mode === 'command'
          ? [
              {
                id: 'command',
                title: 'admin.providers.ms.quick.title' as const,
                body: (
                  <>
                    {say('admin.providers.ms.quick.body')}
                    <CopyList label={t('admin.providers.ms.quick.title')} values={[command]} copyLabel={() => t('admin.providers.copyCommand')} />
                  </>
                ),
              },
            ]
          : [
              { id: 'register', title: 'admin.providers.ms.register.title' as const, body: <>{say('admin.providers.ms.register.body')}{consoleLink}</> },
              {
                id: 'accounts',
                title: 'admin.providers.ms.accounts.title' as const,
                body: (
                  <>
                    {say('admin.providers.ms.accounts.body')}
                    <Choices items={[t('admin.providers.ms.accounts.single'), t('admin.providers.ms.accounts.any'), t('admin.providers.ms.accounts.personal')]} />
                  </>
                ),
              },
              { id: 'redirects', title: 'admin.providers.ms.redirects.title' as const, body: <>{say('admin.providers.ms.redirects.body')}{redirects}</> },
              { id: 'secret', title: 'admin.providers.ms.secret.title' as const, body: say('admin.providers.ms.secret.body') },
              {
                id: 'permissions',
                title: 'admin.providers.ms.permissions.title' as const,
                body: (
                  <>
                    {say('admin.providers.ms.permissions.body')}
                    <CopyList label={t('admin.providers.ms.permissions.title')} values={MICROSOFT_PERMISSIONS} copyLabel={copyValue} />
                  </>
                ),
              },
              { id: 'clientId', title: 'admin.providers.ms.clientId.title' as const, body: say('admin.providers.ms.clientId.body') },
            ]),
      ]
    : [
        { id: 'start', title: 'admin.providers.g.project.title', body: <>{say('admin.providers.g.project.body')}{consoleLink}{already}</> },
        { id: 'gmail', title: 'admin.providers.g.gmail.title', body: say('admin.providers.g.gmail.body') },
        { id: 'branding', title: 'admin.providers.g.branding.title', body: say('admin.providers.g.branding.body') },
        {
          id: 'audience',
          title: 'admin.providers.g.audience.title',
          body: (
            <>
              {say('admin.providers.g.audience.body')}
              <Choices items={[t('admin.providers.g.audience.internal'), t('admin.providers.g.audience.external')]} />
              {say('admin.providers.g.audience.trust')}
              <Disclosure label={t('admin.providers.g.audience.publishing')}>{say('admin.providers.g.audience.publish')}</Disclosure>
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
            </>
          ),
        },
        { id: 'client', title: 'admin.providers.g.client.title', body: <>{say('admin.providers.g.client.body')}{redirects}</> },
      ]

  const steps: GuideStep[] = [
    ...guide,
    {
      id: 'save',
      title: 'admin.providers.step.save',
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
              aria-describedby={problem === 'client_id' ? `${id}-client-error` : undefined}
              onChange={(event) => {
                setClientId(event.target.value)
                changed()
              }}
            />
            {problem === 'client_id' && (
              <p id={`${id}-client-error`} role="alert" className="text-sm text-destructive">
                {t('admin.providers.wrongClientId', { provider: name })}
              </p>
            )}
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
                  aria-describedby={problem === 'secret' ? `${id}-secret-error` : undefined}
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
            {problem === 'secret' && (
              <p id={`${id}-secret-error`} role="alert" className="text-sm text-destructive">
                {t('admin.providers.wrongSecret', { provider: name })}
              </p>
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
          {formError !== null && <Notice tone="danger">{formError}</Notice>}
          {tested && (
            <p role="status" className="text-sm text-success">
              {t('admin.providers.works')}
            </p>
          )}
        </>
      ),
    },
    {
      id: 'approval',
      title: 'admin.providers.step.approval',
      optional: true,
      body: (
        <>
          {say(microsoft ? 'admin.providers.approval.microsoft' : 'admin.providers.approval.google')}
          {note === null ? <p className="text-sm text-muted-foreground">{t('admin.providers.noteNeedsId')}</p> : <AdminNote text={note} />}
        </>
      ),
    },
  ]
  const current = stepId === null ? -1 : Math.max(0, steps.findIndex((step) => step.id === stepId))
  const step = steps[current]

  function go(index: number) {
    const next = steps[index]
    if (next !== undefined) setStepId(next.id)
  }

  function mark(id: string, how: 'done' | 'skipped') {
    setMarks((previous) => ({ ...previous, [id]: how }))
  }

  /** Straight to pasting what is already there; the steps passed count as skipped. */
  function jumpToSave() {
    const target = steps.findIndex((item) => item.id === 'save')
    setMarks((previous) => {
      const next = { ...previous }
      for (const item of steps.slice(0, target)) if (next[item.id] === undefined) next[item.id] = 'skipped'
      return next
    })
    go(target)
  }

  function finish() {
    setStepId(null)
    setMarks({})
    onFinished()
  }

  let forward: ReactNode = null
  if (step?.id === 'save') {
    forward = (
      <>
        <UnavailableIf reason={offlineReason}>
          <Button
            type="button"
            variant="outline"
            disabled={busy !== null || missingSecret}
            aria-describedby={missingSecret ? `${id}-test-reason` : undefined}
            onClick={() => void handleTest()}
          >
            {busy === 'test' ? t('admin.providers.testing') : t('admin.providers.test')}
          </Button>
        </UnavailableIf>
        <UnavailableIf reason={offlineReason}>
          <Button type="submit" disabled={busy !== null || !tested} aria-describedby={tested ? undefined : `${id}-save-reason`}>
            {busy === 'save' ? t('admin.saving') : t('admin.save')}
          </Button>
        </UnavailableIf>
      </>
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
      <form onSubmit={(event) => void handleSave(event)}>
        <Wizard
          label={t('admin.providers.stepsOf', { provider: name })}
          steps={steps.map((item) => ({ id: item.id, label: t(item.title), optional: item.optional }))}
          current={current}
          marks={marks}
          onSelect={go}
          actions={
            <div className="flex flex-col gap-2">
              <WizardActions
                onBack={current > 0 ? () => go(current - 1) : undefined}
                onSkip={step.optional ? () => (step.id === 'approval' ? finish() : (mark(step.id, 'skipped'), go(current + 1))) : undefined}
              >
                {forward}
              </WizardActions>
              {step.id === 'save' && (missingSecret || !tested) && (
                <p id={missingSecret ? `${id}-test-reason` : `${id}-save-reason`} className="text-end text-xs text-muted-foreground">
                  {missingSecret ? t('admin.providers.enterSecret') : t('admin.providers.testFirst')}
                </p>
              )}
            </div>
          }
        >
          {step.body}
        </Wizard>
      </form>
    )

  const remove = (
    <span className="flex items-center gap-2">
      {!fromDashboard && (
        <span id={`${id}-remove-reason`} className="text-xs text-muted-foreground">
          {settings.source === 'none' ? t('admin.providers.nothingSet') : t('admin.notFromDashboard')}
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

  if (wizard === null && !settings.configured) {
    return (
      <Card>
        <CardHeader className="flex flex-row flex-wrap items-center gap-x-3 gap-y-1">
          <CardTitle className="text-lg font-semibold tracking-tight">
            <h2>{name}</h2>
          </CardTitle>
          <StatusBadge tone="neutral">{t(SOURCE_TEXT[settings.source])}</StatusBadge>
          <Button type="button" variant="outline" size="sm" className="ms-auto" onClick={() => setStepId('start')}>
            {t('admin.providers.setUp')}
          </Button>
        </CardHeader>
      </Card>
    )
  }

  return (
    <Card>
      <CardHeader className="flex flex-row flex-wrap items-center gap-x-3 gap-y-1">
        <CardTitle className="text-lg font-semibold tracking-tight">
          <h2>{name}</h2>
        </CardTitle>
        {sourceBadge}
        <span className="ms-auto flex flex-wrap items-center gap-2">
          {settings.configured && wizard !== null && stepId !== 'approval' && (
            <Button type="button" variant="ghost" onClick={finish}>
              {t('common.cancel')}
            </Button>
          )}
          {(settings.configured || wizard === null) && remove}
        </span>
      </CardHeader>
      <CardContent className="flex flex-col gap-6">
        {wizard ?? (
          <>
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
            {storedNote !== null && (
              <div className="flex flex-col gap-1.5">
                <h3 className="text-sm font-semibold">{t('admin.providers.step.approval')}</h3>
                <Say text={microsoft ? t('admin.providers.approval.microsoft') : t('admin.providers.approval.google')} />
                <AdminNote text={storedNote} />
              </div>
            )}
            <div>
              <Button type="button" variant="outline" onClick={() => setStepId('save')}>
                {t('admin.providers.change')}
              </Button>
            </div>
          </>
        )}
        {!settings.configured && wizard !== null && <div className="flex justify-end">{remove}</div>}
      </CardContent>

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
    </Card>
  )
}
