/**
 * A domain's Access page. Its question: what accounts its people may add, Default (the Access page's answer, no list
 * of its own) or one of the same add answers, which gives the domain its own list: that alone decides for its people,
 * even where the default says otherwise. Under an own answer, one list names what differs from it. Folded below, the webmail
 * addresses its people may sign in at besides its own, rarely needed. Both are part of the one `access` setting, so
 * a save sends the rules and every other domain back as they are. Above them, whether its mailboxes need a second
 * factor, changed on its own.
 */
import { useId, useState } from 'react'
import { Link } from 'react-router'
import { LinkIcon } from 'lucide-react'
import { getSettings, listProviders } from '@eigenpost/api'
import type { AccessAddRule, AccessDomain, AccessSetting, AdminDomain, Setting } from '@eigenpost/api/types'
import { Skeleton } from '@eigenpost/ui/components/skeleton'
import { AdminLoadError, PageHeader } from '@/sections/admin-shared'
import { SaveButton, SettingCard } from '@/sections/settings-card'
import { same, useSettingSave } from '@/sections/settings-save'
import { AnswerGroup, EntryField, EntryList, EntryName, LeaveGuard, ListOption, type ListEntry } from '@/sections/access-rows'
import { matchEntry, noneFor } from '@/access-entries'
import { blockingEntry, entryChoices, isBuiltIn } from '@/access-rules'
import { addAnswer, addToList, applyAdd, listOf, reanswer, removeFromList, type AddAnswer, type ListMemory } from '@/access-answers'
import { useBundled } from '@/app-info-state'
import { useDomains, useRouteDomain } from '@/domains-state'
import { useAdminLoad } from '@/use-admin'
import { BlockEntries } from '@/sections/blocklist-section'
import { useAdministratorAddress } from '@/setup/setup-address'
import { DomainSecondFactor } from '@/sections/domain-second-factor'
import { useT } from '@/i18n'

/** A webmail address as stored: `https://` and a host alone; null when what's typed isn't one. */
function webmailAddress(typed: string): string | null {
  const text = typed.trim().toLowerCase()
  if (text === '') return null
  const full = text.includes('://') ? text : `https://${text}`
  if (!URL.canParse(full)) return null
  const url = new URL(full)
  if (url.protocol !== 'https:' || url.hostname === '' || url.pathname !== '/' || url.search !== '' || url.hash !== '') return null
  return url.origin
}

export function DomainAccessSection() {
  const t = useT()
  const name = useRouteDomain() ?? ''
  const domains = useDomains()
  const { data, error, reload } = useAdminLoad(getSettings)
  // A save answers the setting as it now stands.
  const [saved, setSaved] = useState<Setting<AccessSetting> | null>(null)
  const access = saved ?? data?.access ?? null
  const domain = domains.data?.find((item) => item.domain === name) ?? null

  return (
    <div className="flex w-full max-w-3xl flex-col gap-8">
      <PageHeader title={t('admin.section.domainAccess')} lead={t('admin.domainAccess.lead')} />
      {name !== '' && <DomainSecondFactor domain={name} />}
      {error !== null && <AdminLoadError error={error} fallback="admin.settings.loadFailed" onRetry={reload} />}
      {error === null && (access === null || domain === null) && (
        <div role="status">
          <span className="sr-only">{t('admin.loading')}</span>
          <Skeleton className="h-96 w-full rounded-xl" />
        </div>
      )}
      {access !== null && domain !== null && (
        // Keyed by what was saved, so a save starts the page afresh from the answer.
        <DomainAccess key={`${name}-${JSON.stringify(access.value.domains)}`} domain={domain} setting={access} onSaved={setSaved} />
      )}
    </div>
  )
}

function DomainAccess({ domain, setting, onSaved }: { domain: AdminDomain; setting: Setting<AccessSetting>; onSaved: (setting: Setting<AccessSetting>) => void }) {
  const t = useT()
  const id = useId()
  const title = t('admin.domainAccess.title')
  const others = (setting.value.domains ?? []).filter((entry) => entry.domain !== domain.domain)
  const stored: AccessDomain = (setting.value.domains ?? []).find((entry) => entry.domain === domain.domain) ?? { domain: domain.domain, signInAt: [], add: null, blocklist: [] }
  const storedBlock = stored.blocklist ?? []
  const [signInAt, setSignInAt] = useState<string[]>(stored.signInAt)
  const [add, setAdd] = useState<AccessAddRule[] | null>(stored.add)
  // Turning the list off and on again within a visit brings its rows back.
  const [lastAdd, setLastAdd] = useState<AccessAddRule[] | null>(stored.add)
  // What the list held before an answer flipped it, so flipping back brings it back.
  const [memory, setMemory] = useState<ListMemory>({})
  const [addressDraft, setAddressDraft] = useState('')
  const [entryDraft, setEntryDraft] = useState('')
  const [block, setBlock] = useState<string[]>(storedBlock)
  const [blockDraft, setBlockDraft] = useState('')
  const providers = useAdminLoad(listProviders)
  const { save, busy, error } = useSettingSave('access', title, onSaved)
  const dirty = !same(signInAt, stored.signInAt) || !same(add, stored.add) || !same(block, storedBlock)
  const pending = addressDraft.trim() !== '' || (add !== null && entryDraft.trim() !== '') || blockDraft.trim() !== ''
  // The domain's blocklist reaches its own people only, so it can sign out an administrator at this domain.
  const address = useAdministratorAddress(null)
  const atThisDomain = address !== null && address.toLowerCase().endsWith(`@${domain.domain}`)
  const locked = atThisDomain ? blockingEntry(block, address) : null

  const bundled = useBundled()
  const byDefault = addAnswer(setting.value.rules)
  const answer: AddAnswer | 'same' | null = add === null ? 'same' : addAnswer(add)
  const answerLabel: Record<AddAnswer, string> = {
    any: t('admin.access.answer.any'),
    organization: t('admin.access.answer.ownOnly'),
    nothing: t('admin.access.answer.nothing'),
  }

  function answerAdd(next: AddAnswer | 'same') {
    if (next === 'same') {
      if (add !== null) setLastAdd(add)
      setAdd(null)
      return
    }
    // A first list starts from what the default says now, and keeps any exceptions given it earlier in this visit.
    const base = add ?? lastAdd ?? setting.value.rules.filter((rule) => isBuiltIn(rule.match)).map((rule) => ({ match: rule.match, addAccount: rule.addAccount }))
    const answered = reanswer(base, applyAdd(base, next), 'addAccount', memory)
    setMemory(answered.memory)
    setAdd(answered.rules)
  }

  function submit() {
    const entry: AccessDomain = { domain: domain.domain, signInAt, add, blocklist: block }
    // A domain with nothing of its own is left out, as if never set.
    const kept = signInAt.length === 0 && add === null && block.length === 0 ? [] : [entry]
    void save({ rules: setting.value.rules, domains: [...others, ...kept], blocklist: setting.value.blocklist ?? [] })
  }

  // Microsoft accounts can't connect at all until its sign-in is set up; until the providers are known, nothing is said.
  const microsoftBlocked = providers.data !== null && providers.data.find((item) => item.provider === 'microsoft')?.configured !== true
  const effective = add === null ? byDefault : answer

  // The domain's own list, under its own answer.
  const ownList = add === null ? undefined : <AddList rules={add} onChange={setAdd} busy={busy} draft={entryDraft} onDraft={setEntryDraft} />

  return (
    <form
      noValidate
      onSubmit={(event) => {
        event.preventDefault()
        if (dirty && !pending) submit()
      }}
    >
      <LeaveGuard dirty={dirty && !busy} />
      <SettingCard
        id={id}
        anchor="access"
        title={title}
        error={error}
        footer={<SaveButton busy={busy} dirty={dirty} reason={pending ? t('admin.access.entryPending') : locked !== null ? t('admin.settings.locksYouOut') : undefined} />}
        bare
      >
        {/* Signing in comes before adding, so where they sign in is asked first. */}
        <section aria-labelledby={`${id}-sign-in`} className="flex flex-col gap-3">
          <h2 id={`${id}-sign-in`} className="text-base font-semibold">
            {t('admin.domainAccess.signInQuestion', { domain: domain.domain })}
          </h2>
          <SignInAt own={domain.signInAt} addresses={signInAt} draft={addressDraft} onDraft={setAddressDraft} onChange={setSignInAt} busy={busy} />
        </section>

        <AnswerGroup<AddAnswer | 'same'>
          question={t('admin.domainAccess.addQuestion', { domain: domain.domain })}
          value={answer}
          disabled={busy}
          options={[
            { value: 'same', label: t('admin.domainAccess.same'), detail: byDefault === null ? t('admin.domainAccess.defaultMixed') : answerLabel[byDefault] },
            { value: 'any', label: answerLabel.any, detail: t('admin.access.answer.anyDetail') },
            { value: 'organization', label: answerLabel.organization, unavailable: bundled === false ? t('admin.access.noOwnDomains') : undefined, content: ownList },
            { value: 'nothing', label: answerLabel.nothing, detail: t('admin.access.answer.nothingDetail'), content: ownList },
          ]}
          onChoose={answerAdd}
        >
          {microsoftBlocked && effective !== 'nothing' && (
            <p className="max-w-prose text-[0.8rem] text-muted-foreground">
              {t('admin.access.microsoftNotSetUp')}{' '}
              <Link to="/settings/sign-in-providers#microsoft" className="text-foreground underline underline-offset-4">
                {t('admin.access.setUpNow')}
              </Link>
            </p>
          )}
        </AnswerGroup>

        <section aria-labelledby={`${id}-block`} className="flex flex-col gap-3">
          <h2 id={`${id}-block`} className="text-base font-semibold">
            {t('admin.section.blocklist')}
          </h2>
          <p className="-mt-2 max-w-prose text-[0.8rem] text-muted-foreground">{t('admin.domainAccess.blocklistLead', { domain: domain.domain })}</p>
          <BlockEntries list={block} onChange={setBlock} draft={blockDraft} onDraft={setBlockDraft} busy={busy} locked={locked} address={address} level="h3" />
        </section>

      </SettingCard>
    </form>
  )
}

/** The domain's own webmail address, and the others it may sign in at, as a list like the rest. */
function SignInAt({
  own,
  addresses,
  draft,
  onDraft,
  onChange,
  busy,
}: {
  own: string
  addresses: string[]
  draft: string
  onDraft: (value: string) => void
  onChange: (next: string[]) => void
  busy: boolean
}) {
  const t = useT()
  const id = useId()
  const anywhere = own === ''
  const typed = webmailAddress(draft)
  const taken = typed !== null && (typed === webmailAddress(own) || addresses.includes(typed))
  const entry = (address: string): ListEntry => ({ key: address, label: address, name: <EntryName match={address} />, icon: LinkIcon })
  const entries: ListEntry[] = anywhere
    ? addresses.map(entry)
    : [{ ...entry(own), fixed: <span className="shrink-0 text-[0.8rem] text-muted-foreground">{t('admin.domainAccess.own')}</span> }, ...addresses.map(entry)]
  return (
    <div className="flex flex-col gap-3">
      <p id={`${id}-detail`} className="-mt-2 text-[0.8rem] text-muted-foreground">
        {t(anywhere ? 'admin.domainAccess.anywhere' : 'admin.domainAccess.signInAtDetail')}
      </p>
      <EntryList
        title={t('admin.domainAccess.addresses')}
        entries={entries}
        disabled={busy}
        onRemove={(address) => onChange(addresses.filter((item) => item !== address))}
        field={
          <EntryField
            label={t('admin.domainAccess.addAddress')}
            placeholder={t('admin.domainAccess.addressPlaceholder')}
            value={draft}
            choices={typed === null || taken ? [] : [entry(typed)]}
            none={t(taken ? 'admin.access.duplicate' : 'admin.domainAccess.addressInvalid')}
            disabled={busy || anywhere}
            describedBy={anywhere ? `${id}-detail` : undefined}
            onChange={onDraft}
            onPick={(address) => onChange([...addresses, address])}
          />
        }
      />
    </div>
  )
}

/** The domain's own answer's one list: what differs from it, an address, a domain or a service by name. */
function AddList({
  rules,
  onChange,
  busy,
  draft,
  onDraft,
}: {
  rules: AccessAddRule[]
  onChange: (next: AccessAddRule[]) => void
  busy: boolean
  draft: string
  onDraft: (value: string) => void
}) {
  const t = useT()
  const title = t('admin.access.list.allowlist')
  const listed = listOf(rules, 'addAccount').map((rule) => rule.match)
  return (
    <ListOption
      name={title}
      detail={t('admin.access.list.allowlistDetail')}
      count={listed.length}
      disabled={busy}
      onClear={() => {
        onChange(listed.reduce((next, match) => removeFromList(next, 'addAccount', match), rules))
        onDraft('')
        return listed
      }}
      onRestore={(taken) => onChange(taken.reduce((next, match) => addToList(next, 'addAccount', match), rules))}
    >
      <EntryList
        title={title}
        level="h4"
        entries={listed.map((match) => matchEntry(match, t))}
        empty={t('admin.access.list.empty')}
        disabled={busy}
        onRemove={(match) => onChange(removeFromList(rules, 'addAccount', match))}
        field={
          <EntryField
            label={t('admin.access.addTo', { list: title })}
            placeholder={t('admin.access.entryPlaceholder')}
            value={draft}
            choices={entryChoices(draft, listed).map((match) => matchEntry(match, t))}
            none={noneFor(draft, listed, [], t)}
            disabled={busy}
            onChange={onDraft}
            onPick={(match) => onChange(addToList(rules, 'addAccount', match))}
          />
        }
      />
    </ListOption>
  )
}
