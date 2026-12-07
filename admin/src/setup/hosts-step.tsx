/**
 * The admin app's own addresses, `admin.<domain>` suggested and the host this page is open on kept
 * where it can be one. On the mail server Eigenpost installed they are added to its web server, which
 * gets their certificates; either way the DNS records that point the names here are shown to copy,
 * and whether each name reaches this server yet. Saving them is setup's last step.
 */
import { useState } from 'react'
import { getSettings, putSetting } from '@eigenpost/api'
import type { PublicAddresses } from '@eigenpost/api/types'
import { Button } from '@eigenpost/ui/components/button'
import { Notice } from '@eigenpost/ui/components/notice'
import { UnavailableIf } from '@eigenpost/ui/components/unavailable'
import { AdminHostReach, AdminHostRecords, AdminHostsField, LeaveOutDialog } from '@/admin-hosts'
import { hostOf, hostsErrorText, leftOutHost, startingHosts, type HostRules } from '@/admin-host-rules'
import { currentHost, domainOf, isAdminHost, isHostName } from '@/patterns'
import { SetupActions, SetupShell } from '@/setup/setup-shell'
import { StepLoadError, StepSkeleton } from '@/setup/setup-load'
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
  /** Called with the hosts saved; saving them ends setup. */
  onDone: (hosts: string[]) => void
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
            // Beside Eigenpost's own mail server, setup runs on the mail host, which serves the webmail by
            // name; an IP address there reaches Eigenpost directly and can be an admin host.
            webmailHosts: [hostOf(data.webmail.value.url), bundled && isHostName(currentHost()) ? currentHost() : null].filter((host) => host !== null),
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
  onDone: (hosts: string[]) => void
  onBack: () => void
}) {
  const t = useT()
  // Addresses already saved stay, IP addresses included, which the starting suggestions leave out beside Eigenpost's own mail server.
  const [hosts, setHosts] = useState<string[]>(() => [...new Set([...existing.filter(isAdminHost), ...startingHosts(existing, domain, rules)])])
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const [confirming, setConfirming] = useState<string | null>(null)

  // Failures show above the form, also after the leave-out question, which closes either way.
  async function store() {
    setBusy(true)
    setError(null)
    try {
      await putSetting('adminHosts', { hosts })
    } catch (err) {
      setError(hostsErrorText(err, hosts))
      setBusy(false)
      return
    }
    setBusy(false)
    onDone(hosts)
  }

  function save() {
    const missing = leftOutHost(hosts, rules)
    if (missing !== null) setConfirming(missing)
    else void store()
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
          <Button type="button" disabled={busy} onClick={save}>
            {busy ? t('admin.saving') : t('admin.setup.continue')}
          </Button>
        </UnavailableIf>
      </SetupActions>
      <LeaveOutDialog host={confirming} hosts={hosts} onConfirm={store} onClose={() => setConfirming(null)} />
    </div>
  )
}
