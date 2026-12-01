/**
 * The admin app's own addresses, `admin.<domain>` suggested and the host this page is open on kept
 * where it can be one. On the mail server Imapio installed they are added to its web server, which
 * gets their certificates; either way the DNS records that point the names here are shown to copy,
 * and whether each name reaches this server yet.
 */
import { useState } from 'react'
import { getSettings, putSetting } from '@imapio/api'
import type { PublicAddresses } from '@imapio/api/types'
import { Button } from '@imapio/ui/components/button'
import { Notice } from '@imapio/ui/components/notice'
import { UnavailableIf } from '@imapio/ui/components/unavailable'
import { AdminHostReach, AdminHostRecords, AdminHostsField, LeaveOutDialog } from '@/admin-hosts'
import { hostOf, leftOutHost, startingHosts, type HostRules } from '@/admin-host-rules'
import { currentHost, domainOf } from '@/patterns'
import { SetupActions, SetupShell } from '@/setup/setup-shell'
import { StepLoadError, StepSkeleton } from '@/setup/setup-load'
import { setupErrorText } from '@/setup/setup-errors'
import { useAdminLoad } from '@/use-admin'
import { useT } from '@/i18n'

export function HostsStep({
  address,
  bundled,
  addresses,
  onDone,
  onBack,
}: {
  address: string | null
  bundled: boolean
  addresses: PublicAddresses | undefined
  onDone: () => void
  onBack: () => void
}) {
  const t = useT()
  const settings = useAdminLoad(getSettings)
  const data = settings.data
  return (
    <SetupShell screen="hosts" title={t('admin.setup.hosts.title')}>
      {settings.error !== null ? (
        <StepLoadError error={settings.error} onRetry={settings.reload} />
      ) : data === null || address === null ? (
        <StepSkeleton />
      ) : (
        <HostsForm
          rules={{
            bundled,
            // Beside Imapio's own mail server, setup runs on the mail host, which serves the webmail.
            webmailHosts: [hostOf(data.webmail.value.url), bundled ? currentHost() : null].filter((host) => host !== null),
          }}
          existing={data.adminHosts.value.hosts ?? []}
          domain={domainOf(address)}
          addresses={addresses}
          onDone={onDone}
          onBack={onBack}
        />
      )}
    </SetupShell>
  )
}

function HostsForm({
  rules,
  existing,
  domain,
  addresses,
  onDone,
  onBack,
}: {
  rules: HostRules
  existing: string[]
  domain: string
  addresses: PublicAddresses | undefined
  onDone: () => void
  onBack: () => void
}) {
  const t = useT()
  const [hosts, setHosts] = useState<string[]>(() => startingHosts(existing, domain, rules))
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const [confirming, setConfirming] = useState<string | null>(null)

  async function store() {
    await putSetting('adminHosts', { hosts })
    onDone()
  }

  async function save() {
    const missing = leftOutHost(hosts, rules)
    if (missing !== null) {
      setConfirming(missing)
      return
    }
    setBusy(true)
    setError(null)
    try {
      await store()
    } catch (err) {
      setError(setupErrorText(err, 'admin.settings.saveFailed'))
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="flex flex-col gap-4">
      {error !== null && <Notice tone="danger">{error}</Notice>}
      <AdminHostsField hosts={hosts} rules={rules} onChange={setHosts} disabled={busy} />
      <AdminHostRecords hosts={hosts} addresses={addresses} heading="h2" />
      <AdminHostReach hosts={hosts} heading="h2" />
      <SetupActions
        back={
          <Button type="button" variant="ghost" disabled={busy} onClick={onBack}>
            {t('admin.setup.back')}
          </Button>
        }
      >
        <UnavailableIf reason={hosts.length === 0 ? t('admin.setup.hosts.needOne') : undefined}>
          <Button type="button" disabled={busy} onClick={() => void save()}>
            {busy ? t('admin.saving') : t('admin.setup.continue')}
          </Button>
        </UnavailableIf>
      </SetupActions>
      <LeaveOutDialog host={confirming} onConfirm={store} onClose={() => setConfirming(null)} />
    </div>
  )
}
