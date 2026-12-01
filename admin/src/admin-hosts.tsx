/**
 * The admin app's own addresses, as setup and Settings both edit them. The host this page is open on
 * is tagged and kept unless the person confirms leaving it out, since after setup the admin app only
 * answers on the hosts listed; except the webmail's own host (an admin host there would hide the
 * webmail) and, beside the mail server Imapio installed, an IP address, which its web server can't
 * serve. The DNS records each name needs point it at the server's public address; a name only this
 * machine or a private network resolves gets none, nor does the one in use. Whether each host already
 * reaches this server is asked of the host itself.
 */
import { useState } from 'react'
import type { PublicAddresses } from '@imapio/api/types'
import { PatternList } from '@/pattern-list'
import { RecordList } from '@/sections/domain-health'
import { Button } from '@imapio/ui/components/button'
import { ConfirmDialog, StatusBadge } from '@/sections/admin-shared'
import { currentHost, isHostName, isIPv4, isIPv6, isPrivateAddress, isPrivateName } from '@/patterns'
import { useReach, validFor, type HostRules, type Reach } from '@/admin-host-rules'
import type { RecordLine } from '@/dns-record'
import { useT } from '@/i18n'

export function AdminHostsField({
  hosts,
  rules,
  onChange,
  disabled,
}: {
  hosts: string[]
  rules: HostRules
  onChange: (hosts: string[]) => void
  disabled?: boolean
}) {
  const t = useT()
  return (
    <PatternList
      label={t('admin.hosts.names')}
      values={hosts}
      onChange={onChange}
      valid={validFor(rules)}
      invalidText={rules.bundled ? t('admin.patterns.invalidHost') : t('admin.patterns.invalidAdminHost')}
      marked={currentHost()}
      markLabel={t('admin.hosts.thisPage')}
      disabled={disabled}
    />
  )
}

/** A host's reach as a status word. */
export function ReachBadge({ reach }: { reach: Reach }) {
  const t = useT()
  if (reach === 'yes') return <StatusBadge tone="good">{t('admin.hosts.reachable')}</StatusBadge>
  if (reach === 'no') return <StatusBadge tone="warning">{t('admin.hosts.notReachable')}</StatusBadge>
  return <StatusBadge tone="neutral">{t('admin.hosts.checking')}</StatusBadge>
}

/** Each host and whether it reaches this server yet, with Check again. */
export function AdminHostReach({ hosts, heading: Heading }: { hosts: readonly string[]; heading: 'h2' | 'h4' }) {
  const t = useT()
  const [round, setRound] = useState(0)
  const reach = useReach(hosts, round)
  if (hosts.length === 0) return null
  const checking = Object.values(reach).includes('checking')
  return (
    <section aria-labelledby="admin-host-reach" className="flex flex-col gap-1.5">
      <div className="flex items-center justify-between gap-2">
        <Heading id="admin-host-reach" className="text-sm font-medium">
          {t('admin.hosts.reach')}
        </Heading>
        <Button type="button" variant="ghost" size="sm" disabled={checking} onClick={() => setRound((value) => value + 1)}>
          {t('admin.records.checkAgain')}
        </Button>
      </div>
      <ul aria-live="polite" className="flex flex-col divide-y rounded-lg border">
        {hosts.map((host) => (
          <li key={host} className="flex min-w-0 items-center gap-3 px-3 py-2">
            <span dir="ltr" className="min-w-0 flex-1 truncate font-mono text-xs" title={host}>
              {host}
            </span>
            <ReachBadge reach={reach[host]} />
          </li>
        ))}
      </ul>
    </section>
  )
}

/** A usable public address: one a record on the internet can point at. */
function publicAddress(address: string | null | undefined, valid: (value: string) => boolean): string | null {
  return address && valid(address) && !isPrivateAddress(address) ? address : null
}

type HostRecord = Extract<RecordLine, { kind: 'record' }>

function recordsFor(hosts: readonly string[], addresses: PublicAddresses | undefined): { records: HostRecord[]; needed: boolean } {
  const here = currentHost()
  const ipv4 = publicAddress(addresses?.ipv4, isIPv4)
  const ipv6 = publicAddress(addresses?.ipv6, isIPv6)
  const names = hosts.filter((host) => host !== here && isHostName(host) && !isPrivateName(host))
  const records: HostRecord[] = []
  for (const name of names) {
    if (ipv4 !== null) records.push({ kind: 'record', name, type: 'A', value: ipv4, area: null })
    if (ipv6 !== null) records.push({ kind: 'record', name, type: 'AAAA', value: ipv6, area: null })
  }
  return { records, needed: names.length > 0 }
}

export function AdminHostRecords({
  hosts,
  addresses,
  heading: Heading,
}: {
  hosts: readonly string[]
  addresses: PublicAddresses | undefined
  /** The level under the screen's or card's own title. */
  heading: 'h2' | 'h4'
}) {
  const t = useT()
  const { records, needed } = recordsFor(hosts, addresses)
  if (!needed) return null
  return (
    <section aria-labelledby="admin-host-records" className="flex flex-col gap-1.5">
      <Heading id="admin-host-records" className="text-sm font-medium">
        {t('admin.records.title')}
      </Heading>
      {records.length > 0 ? <RecordList lines={records} /> : <p className="text-sm text-muted-foreground">{t('admin.hosts.noAddress')}</p>}
    </section>
  )
}

/** Asks before saving a list without the host in use. */
export function LeaveOutDialog({
  host,
  onConfirm,
  onClose,
}: {
  /** `null` while closed. */
  host: string | null
  onConfirm: () => Promise<void>
  onClose: () => void
}) {
  const t = useT()
  return (
    <ConfirmDialog
      open={host !== null}
      title={t('admin.hosts.leaveOutTitle', { host: host ?? '' })}
      body={t('admin.hosts.leaveOutBody', { host: host ?? '' })}
      confirm={t('admin.hosts.leaveOut')}
      failed="admin.settings.saveFailed"
      onConfirm={onConfirm}
      onClose={onClose}
    />
  )
}
