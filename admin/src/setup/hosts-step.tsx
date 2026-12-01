/**
 * The admin app's own addresses, `admin.<domain>` suggested and the host this page is open on kept
 * where it can be one. On the mail server Imapio installed they are added to its web server, which
 * gets their certificates; either way the DNS records that point the names here are shown to copy,
 * and whether each name reaches this server yet. Saving them is setup's last step.
 */
import { useState } from 'react'
import { ApiError, getSettings, putSetting } from '@imapio/api'
import type { PublicAddresses } from '@imapio/api/types'
import { Button } from '@imapio/ui/components/button'
import { Notice } from '@imapio/ui/components/notice'
import { UnavailableIf } from '@imapio/ui/components/unavailable'
import { AdminHostReach, AdminHostRecords, AdminHostsField, LeaveOutDialog } from '@/admin-hosts'
import { hostOf, leftOutHost, startingHosts, type HostRules } from '@/admin-host-rules'
import { currentHost, domainOf, isAdminHost, isHostName } from '@/patterns'
import { SetupActions, SetupShell } from '@/setup/setup-shell'
import { StepLoadError, StepSkeleton } from '@/setup/setup-load'
import { useAdminLoad } from '@/use-admin'
import { t as translate, useT } from '@/i18n'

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
            // Beside Imapio's own mail server, setup runs on the mail host, which serves the webmail by
            // name; an IP address there reaches Imapio directly and can be an admin host.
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
  // Addresses already saved stay, IP addresses included, which the starting suggestions leave out beside Imapio's own mail server.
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
      <LeaveOutDialog host={confirming} onConfirm={store} onClose={() => setConfirming(null)} />
    </div>
  )
}

/** The host a refusal's `field` (`hosts[i]`) points at, in the list as sent. */
function hostAt(field: string | undefined, sent: readonly string[]): string | null {
  const match = /^hosts\[(\d+)\]$/.exec(field ?? '')
  return match === null ? null : (sent[Number(match[1])] ?? null)
}

/** A failed save in plain words; the server's own message is never shown. */
function hostsErrorText(err: unknown, sent: readonly string[]): string {
  if (err instanceof TypeError) return translate('auth.errors.serverUnreachable')
  if (!(err instanceof ApiError)) return translate('admin.settings.saveFailed')
  const host = hostAt(err.field, sent)
  // The shared error type doesn't list the codes only this route answers.
  const code: string | undefined = err.code
  switch (code) {
    case 'host_in_use':
      return host === null ? translate('admin.setup.hosts.someInUse') : translate('admin.setup.hosts.inUse', { host })
    case 'invalid_request':
      return host === null ? translate('admin.settings.saveFailed') : translate('admin.setup.hosts.invalid', { host })
    case 'web_server_refused':
      return translate('admin.setup.hosts.refused')
    case 'webmail_site_missing':
      return translate('admin.setup.hosts.webmailSiteMissing')
    case 'mail_server_unavailable':
      return translate('admin.mailServerUnavailable')
    case 'administrator_required':
      return translate('admin.setup.hosts.administratorRequired')
    default:
      return translate('admin.settings.saveFailed')
  }
}
