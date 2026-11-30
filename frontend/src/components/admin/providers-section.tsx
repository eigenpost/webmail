/**
 * Settings → Sign-in providers, administrators only: Google and Microsoft sign-in set up from here.
 * Each card has the redirect addresses to paste into the provider's console, a link to it, and the
 * client id and secret pasted back. Save tests first; a refused id or secret is named on its field.
 * The secret is write-only: once set, the card says when, with Replace.
 */
import { useId, useState, type FormEvent } from 'react'
import { CopyIcon, ExternalLinkIcon } from 'lucide-react'
import { AdminHeader, AdminListSkeleton, AdminLoadError } from '@/components/admin/admin-shared'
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
import { UnavailableIf } from '@/components/unavailable'
import { useOfflineReason } from '@/context/connection-context'
import { useNotify } from '@/context/notify-context'
import { useCopyText } from '@/hooks/use-copy-text'
import { adminErrorText, useAdminLoad } from '@/hooks/use-admin'
import { ApiError, deleteProvider, listProviders, putProvider, testProvider } from '@/lib/api'
import type { AdminProvider, AdminSettingSource, ProviderProblem, ProviderSettings, SignInProvider } from '@imapio/api/types'
import { formatFullDate } from '@/lib/format-date'
import { SIGN_IN_PROVIDERS } from '@/lib/provider-sign-in'
import { useT, type TranslationKey } from '@/i18n'

const PROVIDER_NAME: Record<SignInProvider, TranslationKey> = {
  google: 'settings.admin.providers.google',
  microsoft: 'settings.admin.providers.microsoft',
}

const SOURCE_TEXT: Record<AdminSettingSource, TranslationKey> = {
  dashboard: 'settings.admin.source.dashboard',
  file: 'settings.admin.source.file',
  none: 'settings.admin.source.none',
}

/** Microsoft's two shared tenants; anything else is one tenant's id. */
type TenantChoice = 'common' | 'organizations' | 'id'

export function ProvidersSection() {
  const t = useT()
  const { data, error, reload } = useAdminLoad(listProviders)

  return (
    <div className="flex flex-col gap-6">
      <AdminHeader title="settings.section.providers" />

      {error !== null && <AdminLoadError error={error} fallback="settings.admin.providers.loadFailed" onRetry={reload} />}
      {data === null && error === null && <AdminListSkeleton rows={2} />}

      {data !== null && (
        <div className="flex max-w-2xl flex-col gap-4">
          {SIGN_IN_PROVIDERS.map((provider) => {
            const settings = data.find((item) => item.provider === provider)
            if (settings === undefined) {
              return (
                <Card key={provider}>
                  <CardHeader>
                    <CardTitle>
                      <h3>{t(PROVIDER_NAME[provider])}</h3>
                    </CardTitle>
                    <p className="text-sm text-muted-foreground">{t('settings.admin.source.none')}</p>
                  </CardHeader>
                </Card>
              )
            }
            return <ProviderCard key={`${provider}-${JSON.stringify(settings)}`} settings={settings} onChanged={reload} />
          })}
        </div>
      )}
    </div>
  )
}

function ProviderCard({ settings, onChanged }: { settings: AdminProvider; onChanged: () => void }) {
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
    else setFormError(t('settings.admin.providers.unreachable', { provider: name }))
  }

  async function handleTest() {
    changed()
    setBusy('test')
    try {
      const result = await testProvider(settings.provider, body())
      if (result.ok) setTested(true)
      else showProblem(result.problem)
    } catch (err) {
      setFormError(adminErrorText(err, 'settings.admin.providers.testFailed'))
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
      notify({ tone: 'success', text: t('settings.admin.providers.saved', { provider: name }), startedAt })
      onChanged()
    } catch (err) {
      if (err instanceof ApiError && err.code === 'provider_test_failed') showProblem(err.problem)
      else setFormError(adminErrorText(err, 'settings.admin.providers.saveFailed'))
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
      notify({ tone: 'danger', text: adminErrorText(err, 'settings.admin.providers.removeFailed'), startedAt })
    }
  }

  const tenantChoices: Array<{ value: TenantChoice; label: string }> = [
    { value: 'common', label: t('settings.admin.providers.tenantCommon') },
    { value: 'organizations', label: t('settings.admin.providers.tenantOrganizations') },
    { value: 'id', label: t('settings.admin.providers.tenantId') },
  ]
  const fromDashboard = settings.source === 'dashboard'

  return (
    <Card>
      <CardHeader>
        <CardTitle>
          <h3>{name}</h3>
        </CardTitle>
        <p className="text-sm text-muted-foreground">{t(SOURCE_TEXT[settings.source])}</p>
      </CardHeader>
      <CardContent>
        <form className="flex flex-col gap-4" onSubmit={(event) => void handleSave(event)}>
          <div className="flex flex-col gap-1.5">
            <span className="text-sm font-medium">{t('settings.admin.providers.redirects')}</span>
            <ul className="flex flex-col gap-1">
              {settings.redirectUris.map((uri) => (
                <li key={uri} className="flex items-start gap-1 rounded-md bg-muted/60 py-1 ps-2.5 pe-1">
                  <code dir="ltr" className="min-w-0 flex-1 py-1 font-mono text-xs break-all">
                    {uri}
                  </code>
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-sm"
                    className="shrink-0"
                    aria-label={t('settings.admin.providers.copyRedirect')}
                    onClick={() => void copy(uri)}
                  >
                    <CopyIcon />
                  </Button>
                </li>
              ))}
            </ul>
            <a
              href={settings.consoleUrl}
              target="_blank"
              rel="noopener noreferrer"
              className={buttonVariants({ variant: 'outline', size: 'sm', className: 'self-start' })}
            >
              {t('settings.admin.providers.openConsole', { provider: name })}
              <ExternalLinkIcon data-icon="inline-end" className="rtl:-scale-x-100" />
            </a>
          </div>

          {formError !== null && <Notice tone="danger">{formError}</Notice>}

          <div className="flex flex-col gap-1.5">
            <Label htmlFor={`${id}-client`}>{t('settings.admin.providers.clientId')}</Label>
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
                {t('settings.admin.providers.wrongClientId', { provider: name })}
              </p>
            )}
          </div>

          <div className="flex flex-col gap-1.5">
            <Label htmlFor={`${id}-secret`}>{t('settings.admin.providers.secret')}</Label>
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
                  {t('settings.admin.providers.setOn', { date: formatFullDate(settings.secretSetAt ?? '') })}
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
                  {t('settings.admin.providers.replace')}
                </Button>
              </div>
            )}
            {problem === 'secret' && (
              <p id={`${id}-secret-error`} role="alert" className="text-sm text-destructive">
                {t('settings.admin.providers.wrongSecret', { provider: name })}
              </p>
            )}
          </div>

          {microsoft && (
            <div className="flex flex-col gap-1.5">
              <Label htmlFor={`${id}-tenant`}>{t('settings.admin.providers.tenant')}</Label>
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
                  aria-label={t('settings.admin.providers.tenantId')}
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

          {tested && (
            <p role="status" className="text-sm text-emerald-700 dark:text-emerald-400">
              {t('settings.admin.providers.works')}
            </p>
          )}

          <div className="flex flex-wrap gap-2">
            <UnavailableIf reason={offlineReason}>
              <Button
                type="button"
                variant="outline"
                disabled={busy !== null || missingSecret}
                aria-describedby={missingSecret ? `${id}-test-reason` : undefined}
                onClick={() => void handleTest()}
              >
                {busy === 'test' ? t('settings.admin.providers.testing') : t('settings.admin.providers.test')}
              </Button>
            </UnavailableIf>
            <UnavailableIf reason={offlineReason}>
              <Button type="submit" disabled={busy !== null}>
                {busy === 'save' ? t('settings.shared.saving') : t('common.save')}
              </Button>
            </UnavailableIf>
            <Button
              type="button"
              variant="ghost"
              className="hover:text-destructive"
              disabled={!fromDashboard}
              aria-describedby={fromDashboard ? undefined : `${id}-remove-reason`}
              onClick={() => setRemoveOpen(true)}
            >
              {t('settings.admin.providers.remove')}
            </Button>
          </div>
          {(missingSecret || !fromDashboard) && (
            <div className="-mt-2 flex flex-col gap-0.5 text-xs text-muted-foreground">
              {missingSecret && <p id={`${id}-test-reason`}>{t('settings.admin.providers.enterSecret')}</p>}
              {!fromDashboard && <p id={`${id}-remove-reason`}>{t('settings.admin.notFromDashboard')}</p>}
            </div>
          )}
        </form>
      </CardContent>

      <AlertDialog open={removeOpen} onOpenChange={setRemoveOpen}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t('settings.admin.providers.removeTitle', { provider: name })}</AlertDialogTitle>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t('common.cancel')}</AlertDialogCancel>
            <AlertDialogAction variant="destructive" onClick={() => void handleRemove()}>
              {t('settings.admin.providers.removeConfirm')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </Card>
  )
}
