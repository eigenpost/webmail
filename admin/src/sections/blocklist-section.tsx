/**
 * The admin app's Blocklist page: addresses, domains and services that can neither sign in nor be added, whatever
 * Access or a domain's own page says. One list and one Save; the rules and the domains' lists go back unchanged. An
 * entry that would sign the administrator out says so and holds Save. A domain's Access page keeps a list of its own
 * with the same pieces.
 */
import { useId, useState } from 'react'
import { getSettings } from '@imapio/api'
import type { AccessSetting, Setting } from '@imapio/api/types'
import { Skeleton } from '@imapio/ui/components/skeleton'
import { AdminLoadError, Page, PageHeader } from '@/sections/admin-shared'
import { SaveButton, SettingCard } from '@/sections/settings-card'
import { same, useSettingSave } from '@/sections/settings-save'
import { AtSignIcon, BanIcon, Building2Icon, GlobeIcon, NetworkIcon, XIcon } from 'lucide-react'
import { Button } from '@imapio/ui/components/button'
import { Input } from '@imapio/ui/components/input'
import { UnavailableIf } from '@imapio/ui/components/unavailable'
import { EntryName, LeaveGuard, ServiceDetail, type EntryProblem } from '@/sections/access-rows'
import { SERVICE_NAME, blockingEntry, serviceOfMatch, typedMatch } from '@/access-rules'
import { isPattern } from '@/patterns'
import { useAdministratorAddress } from '@/setup/setup-address'
import { useAdminLoad } from '@/use-admin'
import { useT } from '@/i18n'

export function BlocklistSection() {
  const t = useT()
  const { data, error, reload } = useAdminLoad(getSettings)
  // A save answers the setting as it now stands.
  const [saved, setSaved] = useState<Setting<AccessSetting> | null>(null)
  const access = saved ?? data?.access ?? null

  return (
    <Page width="form">
      <PageHeader title={t('admin.section.blocklist')} />
      {error !== null && <AdminLoadError error={error} fallback="admin.settings.loadFailed" onRetry={reload} />}
      {data === null && error === null && (
        <div role="status">
          <span className="sr-only">{t('admin.loading')}</span>
          <Skeleton className="h-48 w-full rounded-xl" />
        </div>
      )}
      {access !== null && <Blocklist setting={access} onSaved={setSaved} />}
    </Page>
  )
}

function Blocklist({ setting, onSaved }: { setting: Setting<AccessSetting>; onSaved: (setting: Setting<AccessSetting>) => void }) {
  const t = useT()
  const id = useId()
  const title = t('admin.section.blocklist')
  const stored = setting.value.blocklist ?? []
  const [list, setList] = useState<string[]>(stored)
  const [draft, setDraft] = useState('')
  const { save, busy, error, field, code, clearError } = useSettingSave('access', title, (next) => {
    setList(next.value.blocklist ?? [])
    onSaved(next)
  })
  const dirty = !same(list, stored)

  const address = useAdministratorAddress(null)
  const lockedMatch = blockingEntry(list, address)
  // The server's own check names the entry by its place in what was sent, which is still what is shown.
  const serverIndex = error !== null && code === 'signin_locks_you_out' ? /^blocklist\[(\d+)\]$/.exec(field ?? '')?.[1] : undefined
  const serverMatch = serverIndex === undefined ? null : (list[Number(serverIndex)] ?? null)

  let reason: string | undefined
  if (draft.trim() !== '') reason = t('admin.access.entryPending')
  else if (lockedMatch !== null) reason = t('admin.settings.locksYouOut')

  return (
    <form
      noValidate
      onSubmit={(event) => {
        event.preventDefault()
        if (dirty && reason === undefined) void save({ rules: setting.value.rules, domains: setting.value.domains ?? [], blocklist: list })
      }}
    >
      <LeaveGuard dirty={dirty && !busy} />
      <SettingCard id={id} anchor="blocklist" title={title} error={serverMatch === null ? error : null} footer={<SaveButton busy={busy} dirty={dirty} reason={reason} />} bare>
        <p className="max-w-prose text-sm text-muted-foreground">{t('admin.blocklist.lead')}</p>
        <BlockEntries
          list={list}
          onChange={(next) => {
            setList(next)
            if (serverMatch !== null) clearError()
          }}
          draft={draft}
          onDraft={setDraft}
          busy={busy}
          locked={lockedMatch ?? serverMatch}
          address={address}
        />
      </SettingCard>
    </form>
  )
}

/**
 * A blocklist as one framed panel: the field adding an entry, always open on top, then what's on it, each with what
 * kind of entry it is. The Blocklist page and a domain's Access tab show the same panel. The entry that would sign the
 * administrator out (`locked`) says so.
 */
export function BlockEntries({
  list,
  onChange,
  draft,
  onDraft,
  busy,
  locked,
  address,
  level = 'h2',
}: {
  list: readonly string[]
  onChange: (next: string[]) => void
  draft: string
  onDraft: (value: string) => void
  busy: boolean
  locked: string | null
  address: string | null
  /** The panel's own heading, read only by screen readers: one below the heading it sits under. */
  level?: 'h2' | 'h3'
}) {
  const t = useT()
  const id = useId()
  const [problem, setProblem] = useState<EntryProblem>(null)
  const name = t('admin.blocklist.entries')
  const Heading = level

  function add() {
    if (draft.trim() === '') {
      setProblem(null)
      return
    }
    const match = typedMatch(draft)
    if (serviceOfMatch(match) === null && !isPattern(match)) {
      setProblem('invalid')
      return
    }
    if (list.includes(match)) {
      setProblem('duplicate')
      return
    }
    onChange([...list, match])
    onDraft('')
    setProblem(null)
  }

  return (
    <section aria-labelledby={id} className="overflow-hidden rounded-xl border bg-card text-card-foreground">
      <Heading id={id} className="sr-only">
        {name}
      </Heading>
      <div className="flex flex-col gap-1.5 border-b p-3">
        <div className="flex items-center gap-2">
          <Input
            autoComplete="off"
            autoCapitalize="none"
            spellCheck={false}
            disabled={busy}
            placeholder={t('admin.access.entryPlaceholder')}
            className="min-w-0 flex-1"
            value={draft}
            aria-label={t('admin.access.addTo', { list: name })}
            aria-invalid={problem !== null}
            aria-describedby={problem === null ? undefined : `${id}-problem`}
            onChange={(event) => {
              onDraft(event.target.value)
              setProblem(null)
            }}
            onKeyDown={(event) => {
              // Enter adds what's typed and never saves the page.
              if (event.key !== 'Enter') return
              event.preventDefault()
              add()
            }}
          />
          <UnavailableIf reason={draft.trim() === '' ? t('admin.patterns.typeFirst') : undefined}>
            <Button type="button" variant="secondary" className="shrink-0 pointer-coarse:min-h-11" disabled={busy} onClick={add}>
              <BanIcon />
              {t('admin.blocklist.add')}
            </Button>
          </UnavailableIf>
        </div>
        {problem !== null && (
          <p id={`${id}-problem`} role="alert" className="text-sm text-destructive">
            {t(problem === 'invalid' ? 'admin.access.invalidEntry' : 'admin.access.duplicate')}
          </p>
        )}
      </div>
      {list.length === 0 ? (
        <p className="flex flex-col items-center gap-2 px-4 py-10 text-sm text-muted-foreground">
          <BanIcon aria-hidden className="size-5" />
          {t('admin.blocklist.empty')}
        </p>
      ) : (
        <ul className="flex flex-col divide-y">
          {list.map((match) => (
            <BlockRow
              key={match}
              match={match}
              busy={busy}
              problem={locked === match ? t('admin.access.locksYouOut', { address: address ?? '' }) : undefined}
              onRemove={() => onChange(list.filter((entry) => entry !== match))}
            />
          ))}
        </ul>
      )}
    </section>
  )
}

/** One blocked entry: a mark for its kind, its name, what it covers, and its Remove. */
function BlockRow({ match, busy, problem, onRemove }: { match: string; busy: boolean; problem: string | undefined; onRemove: () => void }) {
  const t = useT()
  const service = serviceOfMatch(match)
  const kind = match.includes('@') ? 'address' : match.startsWith('*.') ? 'subdomains' : 'domain'
  const Icon = service !== null ? Building2Icon : { address: AtSignIcon, subdomains: NetworkIcon, domain: GlobeIcon }[kind]
  const kindName = { address: t('admin.blocklist.kind.address'), subdomains: t('admin.blocklist.kind.subdomains'), domain: t('admin.blocklist.kind.domain') }[kind]
  const label = service === null ? match : SERVICE_NAME[service]
  return (
    <li className="flex flex-col gap-1 px-3 py-2.5">
      <div className="flex items-center gap-3">
        <span aria-hidden className="grid size-8 shrink-0 place-items-center rounded-md bg-muted text-muted-foreground">
          <Icon className="size-4" />
        </span>
        <div className="flex min-w-0 flex-1 flex-col text-sm">
          <span className="min-w-0 font-medium break-words">{service === null ? <EntryName match={match} /> : label}</span>
          <span className="text-[0.8rem] break-words text-muted-foreground">{service === null ? kindName : <ServiceDetail service={service} />}</span>
        </div>
        <Button
          type="button"
          variant="ghost"
          size="icon-sm"
          className="shrink-0 text-muted-foreground hover:text-foreground pointer-coarse:size-11"
          disabled={busy}
          aria-label={t('admin.patterns.remove', { value: label })}
          onClick={onRemove}
        >
          <XIcon />
        </Button>
      </div>
      {problem !== undefined && <p className="ps-11 text-sm text-destructive">{problem}</p>}
    </li>
  )
}
