/**
 * Setup is done: the admin app's addresses, as links with whether each reaches this server yet, since
 * from now on it opens only there, and the mail server. Open admin app goes to the first address that
 * answers, signed in there by a one-use link, as this page's session isn't sent to another host.
 */
import { useState, type ReactNode } from 'react'
import { getSettings, handoff } from '@eigenpost/api'
import { Button } from '@eigenpost/ui/components/button'
import { Skeleton } from '@eigenpost/ui/components/skeleton'
import { currentHost } from '@/patterns'
import { ReachBadge } from '@/admin-hosts'
import { hostUrl, useReach } from '@/admin-host-rules'
import { SetupActions, SetupShell } from '@/setup/setup-shell'
import { StepLoadError } from '@/setup/setup-load'
import { useAdminLoad } from '@/use-admin'
import { useT } from '@/i18n'
import { FRAME } from '@/frame'

function Row({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="flex flex-col gap-1 px-3 py-2.5 sm:flex-row sm:items-baseline sm:gap-3">
      <dt className="shrink-0 text-xs text-muted-foreground sm:w-32">{label}</dt>
      <dd className="min-w-0 flex-1 text-sm">{children}</dd>
    </div>
  )
}

export function ReadyStep({ bundled, hosts, onOpen }: { bundled: boolean; hosts: readonly string[]; onOpen: () => void }) {
  const t = useT()
  // Beside an existing server, its name is in the settings; the bundled one needs no lookup.
  const settings = useAdminLoad(bundled ? null : getSettings)
  const reach = useReach(hosts)
  const [opening, setOpening] = useState(false)
  const here = currentHost()

  async function open() {
    // Here is still the admin app when it is one of its addresses, and already signed in.
    if (hosts.length === 0 || hosts.includes(here)) {
      onOpen()
      return
    }
    const target = hosts.find((host) => reach[host] === 'yes') ?? hosts[0]
    setOpening(true)
    try {
      const { url } = await handoff(target)
      window.location.assign(url)
    } catch (err) {
      // Without the one-use link the person signs in there.
      console.warn(`Could not hand the session over to ${target}`, err)
      window.location.assign(hostUrl(target))
    }
  }

  const server = settings.data?.mailServers.value.default ?? null

  return (
    <SetupShell screen="ready" title={t('admin.setup.ready.title')}>
      <div className="flex flex-col gap-4">
        <dl className={`${FRAME} flex flex-col divide-y`}>
          <Row label={t('admin.setup.step.hosts')}>
            <ul className="flex flex-col gap-1">
              {hosts.map((host) => (
                <li key={host} className="flex min-w-0 items-center justify-between gap-2">
                  <a dir="ltr" href={hostUrl(host)} className="min-w-0 font-mono text-xs break-all underline underline-offset-4 hover:text-primary">
                    {host}
                  </a>
                  <ReachBadge reach={reach[host]} />
                </li>
              ))}
            </ul>
          </Row>
          <Row label={t('admin.setup.step.server')}>
            {bundled ? (
              t('admin.setup.server.bundled')
            ) : settings.error !== null ? (
              <StepLoadError error={settings.error} onRetry={settings.reload} />
            ) : settings.data === null ? (
              <Skeleton className="h-4 w-40 max-w-full" />
            ) : server === null ? (
              <span className="text-muted-foreground">{t('admin.source.none')}</span>
            ) : (
              <code dir="ltr" className="font-mono text-xs break-all">
                {server.imap.host}
              </code>
            )}
          </Row>
        </dl>
        <SetupActions>
          <Button type="button" disabled={opening} onClick={() => void open()}>
            {t('admin.setup.ready.open')}
          </Button>
        </SetupActions>
      </div>
    </SetupShell>
  )
}
