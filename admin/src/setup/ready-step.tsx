/**
 * After Finish: what was set up, at a glance. The admin app's addresses come first, as links with
 * whether each reaches this server yet, since from now on it opens only there; then the webmail's
 * address, the mail server and two-factor.
 */
import type { ReactNode } from 'react'
import { getSettings } from '@imapio/api'
import { Button } from '@imapio/ui/components/button'
import { useSession } from '@imapio/session/use-session'
import { StatusBadge } from '@/sections/admin-shared'
import { currentHost } from '@/patterns'
import { ReachBadge } from '@/admin-hosts'
import { hostUrl, useReach } from '@/admin-host-rules'
import { SetupActions, SetupShell } from '@/setup/setup-shell'
import { StepLoadError, StepSkeleton } from '@/setup/setup-load'
import { useAdminLoad } from '@/use-admin'
import { useT } from '@/i18n'

function Row({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="flex flex-col gap-1 px-3 py-2.5 sm:flex-row sm:items-baseline sm:gap-3">
      <dt className="shrink-0 text-xs text-muted-foreground sm:w-32">{label}</dt>
      <dd className="min-w-0 flex-1 text-sm">{children}</dd>
    </div>
  )
}

export function ReadyStep({ bundled, onOpen }: { bundled: boolean; onOpen: () => void }) {
  const t = useT()
  const { session } = useSession()
  const settings = useAdminLoad(getSettings)
  const data = settings.data
  const twoFactor = session.status === 'authenticated' && session.twoFactorEnabled
  const hosts = data?.adminHosts.value.hosts ?? []
  const here = currentHost()
  const reach = useReach(hosts)

  function open() {
    // Here is still the admin app when it is one of its addresses; otherwise the first that answers is.
    if (hosts.length === 0 || hosts.includes(here)) onOpen()
    else window.location.assign(hostUrl(hosts.find((host) => reach[host] === 'yes') ?? hosts[0]))
  }

  const webmail = data?.webmail.value.url ?? ''
  const server = data?.mailServers.value.default ?? null

  return (
    <SetupShell screen="ready" title={t('admin.setup.ready.title')}>
      <div className="flex flex-col gap-4">
        {settings.error !== null && <StepLoadError error={settings.error} onRetry={settings.reload} />}
        {data === null && settings.error === null && <StepSkeleton />}
        {data !== null && (
          <dl className="flex flex-col divide-y rounded-lg border">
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
            <Row label={t('admin.settings.webmail.title')}>
              {webmail === '' ? (
                <span className="text-muted-foreground">{t('admin.source.none')}</span>
              ) : (
                <a dir="ltr" href={webmail} className="font-mono text-xs break-all underline underline-offset-4 hover:text-primary">
                  {webmail}
                </a>
              )}
            </Row>
            <Row label={t('admin.setup.step.server')}>
              {bundled ? (
                t('admin.setup.server.bundled')
              ) : server === null ? (
                <span className="text-muted-foreground">{t('admin.source.none')}</span>
              ) : (
                <code dir="ltr" className="font-mono text-xs break-all">
                  {server.imap.host}
                </code>
              )}
            </Row>
            <Row label={t('admin.setup.step.twoFactor')}>
              <StatusBadge tone={twoFactor ? 'good' : 'warning'}>{twoFactor ? t('admin.setup.twoFactor.on') : t('admin.setup.twoFactor.off')}</StatusBadge>
            </Row>
          </dl>
        )}
        <SetupActions>
          <Button type="button" onClick={open}>
            {t('admin.setup.ready.open')}
          </Button>
        </SetupActions>
      </div>
    </SetupShell>
  )
}
