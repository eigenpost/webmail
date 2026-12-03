/**
 * A domain's Access page. Its question: what accounts its people may add, Default (the Access page's answer, no list
 * of its own) or one of the same add answers, which gives the domain its own list: that alone decides for its people,
 * even where the default says otherwise. Under an own answer, one list names what differs from it. Folded below, the webmail
 * addresses its people may sign in at besides its own, rarely needed. Both are part of the one `access` setting, so
 * a save sends the rules and every other domain back as they are.
 */
import { useId, useState, type ReactNode } from 'react'
import { Link } from 'react-router'
import { XIcon } from 'lucide-react'
import { getSettings, listProviders } from '@imapio/api'
import type { AccessAddRule, AccessDomain, AccessSetting, AdminDomain, Setting } from '@imapio/api/types'
import { Button } from '@imapio/ui/components/button'
import { Skeleton } from '@imapio/ui/components/skeleton'
import { AdminLoadError, Disclosure, PageHeader } from '@/sections/admin-shared'
import { SaveButton, SettingCard } from '@/sections/settings-card'
import { same, useSettingSave } from '@/sections/settings-save'
import { AnswerGroup, EntryField, EntryList, EntryName, LeaveGuard, ListOption, ServiceDetail, type EntryProblem, type ListEntry } from '@/sections/access-rows'
import { SERVICE_NAME, blockingEntry, isBuiltIn, serviceOfMatch, typedMatch } from '@/access-rules'
import { addAnswer, addToList, applyAdd, listOf, reanswer, removeFromList, type AddAnswer, type ListMemory } from '@/access-answers'
import { useBundled } from '@/app-info-state'
import { isPattern } from '@/patterns'
import { useDomains, useRouteDomain } from '@/domains-state'
import { useAdminLoad } from '@/use-admin'
import { BlockEntries } from '@/sections/blocklist-section'
import { useAdministratorAddress } from '@/setup/setup-address'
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
      <PageHeader title={t('admin.section.domainAccess')} />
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
              <Link to="/sign-in-providers#microsoft" className="text-foreground underline underline-offset-4">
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

        {/* Rarely needed, so folded, and open while it holds more than the domain's own address. */}
        <Disclosure heading defaultOpen={stored.signInAt.length > 0} label={t('admin.domainAccess.signInQuestion', { domain: domain.domain })}>
          <SignInAt domain={domain.domain} own={domain.signInAt} addresses={signInAt} draft={addressDraft} onDraft={setAddressDraft} onChange={setSignInAt} busy={busy} />
        </Disclosure>
      </SettingCard>
    </form>
  )
}

/** The domain's own address, and the others its people may sign in at. */
function SignInAt({
  domain,
  own,
  addresses,
  draft,
  onDraft,
  onChange,
  busy,
}: {
  domain: string
  own: string
  addresses: string[]
  draft: string
  onDraft: (value: string) => void
  onChange: (next: string[]) => void
  busy: boolean
}) {
  const t = useT()
  const id = useId()
  const [problem, setProblem] = useState<'invalid' | 'duplicate' | null>(null)
  const anywhere = own === ''

  function add() {
    if (draft.trim() === '') {
      setProblem(null)
      return
    }
    const address = webmailAddress(draft)
    if (address === null) {
      setProblem('invalid')
      return
    }
    if (address === webmailAddress(own) || addresses.includes(address)) {
      setProblem('duplicate')
      return
    }
    onChange([...addresses, address])
    onDraft('')
    setProblem(null)
  }

  const message = problem === null ? null : t(problem === 'invalid' ? 'admin.domainAccess.addressInvalid' : 'admin.access.duplicate')
  const field = (
    <EntryField
      label={t('admin.domainAccess.addAddress')}
      placeholder={t('admin.domainAccess.addressPlaceholder')}
      value={draft}
      problem={message}
      disabled={busy}
      unavailable={anywhere ? t('admin.domainAccess.anywhere') : undefined}
      describedBy={anywhere ? `${id}-anywhere` : undefined}
      onChange={(value) => {
        onDraft(value)
        setProblem(null)
      }}
      onAdd={add}
    />
  )
  return (
    <section aria-label={t('admin.domainAccess.signInQuestion', { domain })} className="flex flex-col gap-4">
      {!anywhere && <p className="text-[0.8rem] text-muted-foreground">{t('admin.domainAccess.signInAtDetail')}</p>}
      {anywhere ? (
        <p id={`${id}-anywhere`} className="text-sm text-muted-foreground">
          {t('admin.domainAccess.anywhere')}
        </p>
      ) : null}
      {anywhere ? (
        field
      ) : (
        <ul className="flex flex-col divide-y border-y">
          <Line action={<span className="text-[0.8rem] text-muted-foreground">{t('admin.domainAccess.own')}</span>}>{own}</Line>
          {addresses.map((address) => (
            <Line
              key={address}
              action={
                <Button
                  type="button"
                  variant="ghost"
                  size="icon-sm"
                  className="text-muted-foreground hover:text-foreground pointer-coarse:size-11"
                  disabled={busy}
                  aria-label={t('admin.patterns.remove', { value: address })}
                  onClick={() => onChange(addresses.filter((item) => item !== address))}
                >
                  <XIcon />
                </Button>
              }
            >
              {address}
            </Line>
          ))}
          <li className="py-1.5">{field}</li>
        </ul>
      )}
    </section>
  )
}

function Line({ action, children }: { action: ReactNode; children: ReactNode }) {
  return (
    <li className="flex min-h-12 items-center gap-2 py-2">
      <span dir="ltr" className="min-w-0 flex-1 text-sm font-medium break-all">
        {children}
      </span>
      {action}
    </li>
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
  const [problem, setProblem] = useState<EntryProblem>(null)
  const title = t('admin.access.list.allowlist')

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
    if (listOf(rules, 'addAccount').some((rule) => rule.match === match)) {
      setProblem('duplicate')
      return
    }
    onChange(addToList(rules, 'addAccount', match))
    onDraft('')
    setProblem(null)
  }

  const entries: ListEntry[] = listOf(rules, 'addAccount').map((rule) => {
    const service = serviceOfMatch(rule.match)
    return {
      key: rule.match,
      label: service === null ? rule.match : SERVICE_NAME[service],
      name: service === null ? <EntryName match={rule.match} /> : SERVICE_NAME[service],
      detail: service === null ? undefined : <ServiceDetail service={service} />,
    }
  })

  return (
    <ListOption
      name={title}
      detail={t('admin.access.list.allowlistDetail')}
      count={entries.length}
      disabled={busy}
      onClear={() => {
        const taken = listOf(rules, 'addAccount').map((rule) => rule.match)
        onChange(taken.reduce((next, match) => removeFromList(next, 'addAccount', match), rules))
        onDraft('')
        setProblem(null)
        return taken
      }}
      onRestore={(taken) => onChange(taken.reduce((next, match) => addToList(next, 'addAccount', match), rules))}
    >
      <EntryList
        title={title}
        titleHidden
        entries={entries}
        disabled={busy}
        onRemove={(match) => onChange(removeFromList(rules, 'addAccount', match))}
        field={
          <EntryField
            label={t('admin.access.addTo', { list: title })}
            placeholder={t('admin.access.entryPlaceholder')}
            startOpen={entries.length === 0}
            value={draft}
            problem={problem === null ? null : t(problem === 'invalid' ? 'admin.access.invalidEntry' : 'admin.access.duplicate')}
            disabled={busy}
            onChange={(value) => {
              onDraft(value)
              setProblem(null)
            }}
            onAdd={add}
          />
        }
      />
    </ListOption>
  )
}
