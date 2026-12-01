/**
 * The admin app's own addresses, `admin.<domain>` suggested. On the mail server Imapio installed, they
 * are added to its web server, which gets their certificates; elsewhere the DNS records that point
 * them here are shown to copy.
 */
import { useState } from 'react'
import { getSettings, putSetting } from '@imapio/api'
import { Button } from '@imapio/ui/components/button'
import { Notice } from '@imapio/ui/components/notice'
import { UnavailableIf } from '@imapio/ui/components/unavailable'
import { CopyButton } from '@/sections/admin-shared'
import { PatternList } from '@/pattern-list'
import { domainOf, isHostName } from '@/patterns'
import { SetupActions, SetupShell } from '@/setup/setup-shell'
import { StepLoadError, StepSkeleton } from '@/setup/setup-load'
import { setupErrorText } from '@/setup/setup-errors'
import { useAdminLoad } from '@/use-admin'
import { useT } from '@/i18n'

const IPV4 = /^\d{1,3}(\.\d{1,3}){3}$/

/** The record pointing `host` at where this page is open. */
function recordFor(host: string, here: string): { name: string; type: string; value: string } {
  if (IPV4.test(here)) return { name: host, type: 'A', value: here }
  if (here.startsWith('[')) return { name: host, type: 'AAAA', value: here.slice(1, -1) }
  return { name: host, type: 'CNAME', value: here }
}

export function HostsStep({
  address,
  bundled,
  onDone,
  onBack,
}: {
  address: string | null
  bundled: boolean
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
          initial={data.adminHosts.value.hosts.length > 0 ? data.adminHosts.value.hosts : [`admin.${domainOf(address)}`]}
          bundled={bundled}
          onDone={onDone}
          onBack={onBack}
        />
      )}
    </SetupShell>
  )
}

function HostsForm({ initial, bundled, onDone, onBack }: { initial: string[]; bundled: boolean; onDone: () => void; onBack: () => void }) {
  const t = useT()
  const [hosts, setHosts] = useState<string[]>(() => initial.filter(isHostName))
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const here = window.location.hostname

  async function save() {
    setBusy(true)
    setError(null)
    try {
      await putSetting('adminHosts', { hosts })
      onDone()
    } catch (err) {
      setError(setupErrorText(err, 'admin.settings.saveFailed'))
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="flex flex-col gap-4">
      {error !== null && <Notice tone="danger">{error}</Notice>}
      <PatternList
        label={t('admin.setup.hosts.names')}
        values={hosts}
        onChange={setHosts}
        valid={isHostName}
        placeholder="admin.example.com"
        invalidText={t('admin.patterns.invalidHost')}
        disabled={busy}
      />
      {!bundled && hosts.length > 0 && (
        <section aria-labelledby="setup-records" className="flex flex-col gap-1.5">
          <h2 id="setup-records" className="text-sm font-medium">
            {t('admin.records.title')}
          </h2>
          <ul className="flex flex-col gap-1">
            {hosts.map((host) => {
              const record = recordFor(host, here)
              return (
                <li key={host} className="grid grid-cols-[3.5rem_minmax(0,1fr)_auto] items-start gap-x-2 rounded-md bg-muted/50 py-1.5 ps-2.5 pe-1 text-xs">
                  <span className="py-1 text-muted-foreground">{t('admin.records.name')}</span>
                  <code dir="ltr" className="min-w-0 py-1 font-mono break-all">
                    {record.name}
                  </code>
                  <CopyButton text={record.name} label={t('admin.records.copyName', { type: record.type })} />
                  <span className="py-1 text-muted-foreground">{t('admin.records.type')}</span>
                  <code dir="ltr" className="col-span-2 py-1 font-mono font-medium">
                    {record.type}
                  </code>
                  <span className="py-1 text-muted-foreground">{t('admin.records.value')}</span>
                  <code dir="ltr" className="min-w-0 py-1 font-mono break-all">
                    {record.value}
                  </code>
                  <CopyButton text={record.value} label={t('admin.records.copyValue', { type: record.type })} />
                </li>
              )
            })}
          </ul>
        </section>
      )}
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
    </div>
  )
}
