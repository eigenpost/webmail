/**
 * The admin app's Sign-in providers page: the services people can sign in through on the service's own page
 * (OAuth), so Imapio never keeps their password. One row each, saying what mail it covers, with its set-up,
 * change and removal. A provider this server doesn't offer shows, disabled, with why.
 * Who may sign in or be added is Accounts' question, not this page's.
 */
import { useId } from 'react'
import { useLocation } from 'react-router'
import { listProviders } from '@imapio/api'
import type { AdminProvider, SignInProvider } from '@imapio/api/types'
import { Skeleton } from '@imapio/ui/components/skeleton'
import { AdminLoadError, Page, PageHeader, PageLead } from '@/sections/admin-shared'
import { ProviderCard, ProviderUnavailable } from '@/sections/outside-accounts'
import { SIGN_IN_PROVIDERS } from '@imapio/session/provider-sign-in'
import { SERVICE_NAME } from '@/access-rules'
import { useAdminLoad } from '@/use-admin'
import { useT } from '@/i18n'

export function SignInProvidersSection() {
  const t = useT()
  const providers = useAdminLoad(listProviders)
  // "Set up now" on Accounts or a domain's page links here with the provider named.
  const arrivedFor = useLocation().hash.slice(1)

  return (
    <Page width="form">
      <PageHeader title={t('admin.section.signInProviders')} />
      <PageLead>{t('admin.providers.lead')}</PageLead>
      {providers.error !== null && <AdminLoadError error={providers.error} fallback="admin.providers.loadFailed" onRetry={providers.reload} />}
      {providers.data === null && providers.error === null && (
        <div role="status">
          <span className="sr-only">{t('admin.loading')}</span>
          <Skeleton className="h-48 w-full rounded-xl" />
        </div>
      )}
      {providers.data !== null && (
        <ul className="flex flex-col divide-y border-y">
          {SIGN_IN_PROVIDERS.map((provider) => (
            <ProviderRow key={provider} provider={provider} settings={providers.data?.find((item) => item.provider === provider)} reloading={providers.loading} onChanged={providers.reload} openOnArrival={arrivedFor === provider} />
          ))}
        </ul>
      )}
    </Page>
  )
}

/** One provider: its name, the mail it covers, and its set-up (or why this server doesn't offer it). */
function ProviderRow({
  provider,
  settings,
  reloading,
  onChanged,
  openOnArrival,
}: {
  provider: SignInProvider
  settings: AdminProvider | undefined
  reloading: boolean
  onChanged: () => void
  openOnArrival: boolean
}) {
  const t = useT()
  const id = useId()
  return (
    <li id={provider} className="flex scroll-mt-6 flex-col gap-2 py-4">
      <div className="flex flex-col gap-0.5 text-sm">
        <span className="font-medium">{SERVICE_NAME[provider]}</span>
        <span className="text-[0.8rem] text-muted-foreground">{t(provider === 'google' ? 'admin.signInProviders.google' : 'admin.signInProviders.microsoft')}</span>
      </div>
      {settings === undefined ? (
        <ProviderUnavailable provider={provider} reasonId={`${id}-why`} />
      ) : (
        <ProviderCard settings={settings} reloading={reloading} onChanged={onChanged} reasonId={`${id}-why`} openOnArrival={openOnArrival} />
      )}
    </li>
  )
}
