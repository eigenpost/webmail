/**
 * The admin app's own addresses, as setup and Settings both edit them. The host this page is open on
 * is tagged, offered when it isn't listed, and kept unless the person confirms leaving it out, since
 * after setup the admin app only answers on the hosts listed; except the webmail's own host (an admin
 * host there would hide the webmail) and, beside the mail server Eigenpost installed, an IP address, which
 * its web server can't serve. The DNS records each name needs point it at the server's public address; a name only this
 * machine or a private network resolves gets none, nor does the one in use. What each name points at
 * in public DNS is asked of the server, except for such a private name, and whether it already reaches
 * this server of the host itself.
 */
import { useState } from 'react'
import { GlobeIcon, PlusIcon } from 'lucide-react'
import type { PublicAddresses } from '@eigenpost/api/types'
import { EntryField, EntryList, EntryName, type ListEntry } from '@/sections/access-rows'
import { RecordList } from '@/sections/domain-health'
import { Button } from '@eigenpost/ui/components/button'
import { ConfirmDialog, StatusBadge } from '@/sections/admin-shared'
import { currentHost, isHostName, isIPv4, isIPv6, isPrivateAddress, isPrivateName } from '@/patterns'
import { useDns, useReach, validFor, type Dns, type HostRules, type Reach } from '@/admin-host-rules'
import type { RecordLine } from '@/dns-record'
import { useT } from '@/i18n'
import { FRAME } from '@/frame'

export function AdminHostsField({
  hosts,
  rules,
  onChange,
  disabled = false,
}: {
  hosts: string[]
  rules: HostRules
  onChange: (hosts: string[]) => void
  disabled?: boolean
}) {
  const t = useT()
  const [draft, setDraft] = useState('')
  const here = currentHost()
  const valid = validFor(rules)
  const offerHere = valid(here) && !hosts.includes(here) && !rules.webmailHosts.includes(here)
  const typed = draft.trim().toLowerCase()
  const taken = hosts.includes(typed)
  const entry = (host: string): ListEntry => ({ key: host, label: host, name: <EntryName match={host} />, icon: GlobeIcon, detail: host === here ? t('admin.hosts.thisPage') : undefined })
  const title = t('admin.hosts.listName')
  return (
    <div className="flex flex-col gap-2">
      <EntryList
        title={title}
        entries={hosts.map(entry)}
        disabled={disabled}
        onRemove={(host) => onChange(hosts.filter((item) => item !== host))}
        field={
          <EntryField
            label={title}
            placeholder={t('admin.hosts.placeholder')}
            value={draft}
            choices={typed === '' || taken || !valid(typed) ? [] : [entry(typed)]}
            none={t(taken ? 'admin.access.duplicate' : rules.bundled ? 'admin.patterns.invalidHost' : 'admin.patterns.invalidAdminHost')}
            disabled={disabled}
            onChange={setDraft}
            onPick={(host) => onChange([...hosts, host])}
          />
        }
      />
      {offerHere && (
        <Button
          type="button"
          variant="outline"
          size="sm"
          className="h-auto min-h-7 max-w-full self-start py-1 text-start whitespace-normal"
          disabled={disabled}
          onClick={() => onChange([...hosts, here])}
        >
          <PlusIcon />
          <span className="min-w-0 break-all">{t('admin.hosts.addHere', { host: here })}</span>
        </Button>
      )}
    </div>
  )
}

/** A host's reach as a status word. */
export function ReachBadge({ reach }: { reach: Reach }) {
  const t = useT()
  if (reach === 'yes') return <StatusBadge tone="good">{t('admin.hosts.reachable')}</StatusBadge>
  if (reach === 'no') return <StatusBadge tone="warning">{t('admin.hosts.notReachable')}</StatusBadge>
  return <StatusBadge tone="neutral">{t('admin.hosts.checking')}</StatusBadge>
}

/** What a host points at in public DNS, as a status word and, when elsewhere, the addresses; nothing for a private name. */
function DnsBadge({ dns }: { dns: Dns }) {
  const t = useT()
  if (dns === 'private') return null
  if (dns === 'checking') return <StatusBadge tone="neutral">{t('admin.hosts.checking')}</StatusBadge>
  if (dns === 'failed') return <StatusBadge tone="neutral">{t('admin.hosts.dnsFailed')}</StatusBadge>
  if (dns.ok) return <StatusBadge tone="good">{t('admin.hosts.pointsHere')}</StatusBadge>
  if (dns.addresses.length === 0) return <StatusBadge tone="warning">{t('admin.hosts.notFound')}</StatusBadge>
  return (
    <>
      <StatusBadge tone="warning">{t('admin.hosts.pointsElsewhere')}</StatusBadge>
      <span dir="ltr" className="font-mono text-xs break-all text-muted-foreground">
        {dns.addresses.join(', ')}
      </span>
    </>
  )
}

/** Each host, what it points at in public DNS and whether it reaches this server yet, with Check again. */
export function AdminHostReach({ hosts, heading: Heading }: { hosts: readonly string[]; heading: 'h2' | 'h3' | 'h4' }) {
  const t = useT()
  const [round, setRound] = useState(0)
  const reach = useReach(hosts, round)
  const dns = useDns(hosts, round)
  if (hosts.length === 0) return null
  const checking = Object.values(reach).includes('checking') || Object.values(dns).includes('checking')
  return (
    <section aria-labelledby="admin-host-reach" className="flex flex-col gap-1.5">
      <div className="flex items-center justify-between gap-2">
        <Heading id="admin-host-reach" className="text-sm font-medium">
          {t('admin.hosts.status')}
        </Heading>
        <Button type="button" variant="ghost" size="sm" disabled={checking} onClick={() => setRound((value) => value + 1)}>
          {t('admin.records.checkAgain')}
        </Button>
      </div>
      <ul aria-live="polite" className={`${FRAME} flex flex-col divide-y`}>
        {hosts.map((host) => (
          <li key={host} className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1.5 px-3 py-2">
            <span dir="ltr" className="min-w-0 flex-1 basis-40 font-mono text-xs break-all">
              {host}
            </span>
            <span className="flex min-w-0 flex-wrap items-center gap-1.5">
              <DnsBadge dns={dns[host]} />
              <ReachBadge reach={reach[host]} />
            </span>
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
  heading: 'h2' | 'h3' | 'h4'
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

/**
 * Asks before saving a list without the host in use, saying whether another address on the list already
 * reaches this server or at least points here, so the person knows they can still get back in.
 */
export function LeaveOutDialog({
  host,
  hosts,
  onConfirm,
  onClose,
}: {
  /** `null` while closed. */
  host: string | null
  /** The list about to be saved. */
  hosts: readonly string[]
  onConfirm: () => Promise<void>
  onClose: () => void
}) {
  const t = useT()
  const asked = host === null ? [] : hosts
  const reach = useReach(asked)
  const dns = useDns(asked)
  const reaching = asked.find((other) => reach[other] === 'yes')
  const pointing = asked.find((other) => {
    const answer = dns[other]
    return typeof answer === 'object' && answer.ok
  })
  const checking = asked.some((other) => reach[other] === 'checking')
  const after =
    reaching !== undefined
      ? t('admin.hosts.leaveOutStill', { other: reaching })
      : checking
        ? t('admin.hosts.leaveOutChecking')
        : pointing !== undefined
          ? t('admin.hosts.leaveOutPoints', { other: pointing })
          : t('admin.hosts.leaveOutNone')
  return (
    <ConfirmDialog
      open={host !== null}
      title={t('admin.hosts.leaveOutTitle', { host: host ?? '' })}
      body={`${t('admin.hosts.leaveOutBody', { host: host ?? '' })} ${after}`}
      confirm={t('admin.hosts.leaveOut')}
      failed="admin.settings.saveFailed"
      onConfirm={onConfirm}
      onClose={onClose}
    />
  )
}
