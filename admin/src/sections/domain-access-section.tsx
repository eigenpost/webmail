/**
 * A domain's Access page: where its people may sign in besides its own webmail address, and which accounts they may
 * add. Its add list, once turned on, alone decides for them, even where Accounts says Off; while off, Accounts
 * decides. The rows are Accounts' rows, each Add or Off, with one more: your other domains, since this domain's
 * people may or may not add mailboxes there. Both lists are part of the one `access` setting, so a save sends the
 * rules and every other domain back as they are.
 */
import { useId, useState, type ReactNode } from 'react'
import { useNavigate } from 'react-router'
import { XIcon } from 'lucide-react'
import { getSettings, listProviders } from '@imapio/api'
import type { AccessAddRule, AccessDomain, AccessSetting, AdminDomain, ExternalService, Setting } from '@imapio/api/types'
import { Button } from '@imapio/ui/components/button'
import { Skeleton } from '@imapio/ui/components/skeleton'
import { Switch } from '@imapio/ui/components/switch'
import { AdminLoadError, Disclosure, PageHeader, SectionHeading } from '@/sections/admin-shared'
import { SaveButton, SettingCard } from '@/sections/settings-card'
import { same, useSettingSave } from '@/sections/settings-save'
import { SetUpLine } from '@/sections/outside-accounts'
import { AccessGroup, ChoiceRow, EntryField, EntryName, LeaveGuard, ServiceDetail, type EntryProblem } from '@/sections/access-rows'
import { EXTERNAL_SERVICES, PLAIN_EXAMPLE, SERVICE_NAME, isBuiltIn, isSignInProvider, serviceMatch } from '@/access-rules'
import { isPattern } from '@/patterns'
import { useDomains, useRouteDomain } from '@/domains-state'
import { useAdminLoad } from '@/use-admin'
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
  const stored: AccessDomain = (setting.value.domains ?? []).find((entry) => entry.domain === domain.domain) ?? { domain: domain.domain, signInAt: [], add: null }
  const [signInAt, setSignInAt] = useState<string[]>(stored.signInAt)
  const [add, setAdd] = useState<AccessAddRule[] | null>(stored.add)
  // Turning the list off and on again within a visit brings its rows back.
  const [lastAdd, setLastAdd] = useState<AccessAddRule[] | null>(stored.add)
  const [addressDraft, setAddressDraft] = useState('')
  const [entryDraft, setEntryDraft] = useState('')
  const providers = useAdminLoad(listProviders)
  const { save, busy, error } = useSettingSave('access', title, onSaved)
  const dirty = !same(signInAt, stored.signInAt) || !same(add, stored.add)
  const pending = addressDraft.trim() !== '' || (add !== null && entryDraft.trim() !== '')

  function turnList(on: boolean) {
    if (!on) {
      setLastAdd(add)
      setAdd(null)
      return
    }
    // A first list starts from what Accounts says now, so nothing changes until a row does.
    setAdd(lastAdd ?? setting.value.rules.filter((rule) => isBuiltIn(rule.match)).map((rule) => ({ match: rule.match, addAccount: rule.addAccount })))
  }

  function submit() {
    const entry: AccessDomain = { domain: domain.domain, signInAt, add }
    // A domain with nothing of its own is left out, as if never set.
    const kept = signInAt.length === 0 && add === null ? [] : [entry]
    void save({ rules: setting.value.rules, domains: [...others, ...kept] })
  }

  const microsoftReady = providers.data === null || providers.data.some((item) => item.provider === 'microsoft' && item.configured)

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
        footer={<SaveButton busy={busy} dirty={dirty} reason={pending ? t('admin.access.entryPending') : undefined} />}
        bare
      >
        <div className="flex flex-col gap-8">
          <SignInAt own={domain.signInAt} addresses={signInAt} draft={addressDraft} onDraft={setAddressDraft} onChange={setSignInAt} busy={busy} />

          <section aria-labelledby={`${id}-add`} className="flex flex-col gap-4">
            <SectionHeading id={`${id}-add`} title={t('admin.domainAccess.addList')}>
              <Switch checked={add !== null} disabled={busy} aria-labelledby={`${id}-add`} aria-describedby={`${id}-add-state`} onCheckedChange={turnList} />
            </SectionHeading>
            <p id={`${id}-add-state`} className="text-sm text-muted-foreground">
              {add === null ? t('admin.domainAccess.follows') : t('admin.domainAccess.instead', { domain: domain.domain })}
            </p>
            {add !== null && <AddList rules={add} onChange={setAdd} busy={busy} microsoftReady={microsoftReady} draft={entryDraft} onDraft={setEntryDraft} domain={domain.domain} />}
          </section>
        </div>
      </SettingCard>
    </form>
  )
}

/** The domain's own address, and the others its people may sign in at. */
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
  return (
    <section aria-labelledby={`${id}-title`} className="flex flex-col gap-4">
      <SectionHeading id={`${id}-title`} title={t('admin.domainAccess.signInAt')} />
      {anywhere ? (
        <p id={`${id}-anywhere`} className="text-sm text-muted-foreground">
          {t('admin.domainAccess.anywhere')}
        </p>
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
        </ul>
      )}
      <EntryField
        label={t('admin.domainAccess.addAddress')}
        placeholder="https://mail.example.com"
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

type Choice = 'add' | 'off'

/** The domain's own add list: your other domains, then Accounts' rows, each Add or Off. */
function AddList({
  rules,
  onChange,
  busy,
  microsoftReady,
  draft,
  onDraft,
  domain,
}: {
  rules: AccessAddRule[]
  onChange: (next: AccessAddRule[]) => void
  busy: boolean
  microsoftReady: boolean
  draft: string
  onDraft: (value: string) => void
  /** This page's domain, left out of "your domains" shown. */
  domain: string
}) {
  const t = useT()
  const id = useId()
  const navigate = useNavigate()
  const [problem, setProblem] = useState<EntryProblem>(null)
  const domains = useDomains().data

  const own = rules.find((rule) => rule.match === 'own')
  const rest = rules.find((rule) => rule.match === '*')
  const patterns = rules.filter((rule) => !isBuiltIn(rule.match))
  const services = EXTERNAL_SERVICES.flatMap((service) => {
    const rule = rules.find((item) => item.match === serviceMatch(service))
    return rule === undefined ? [] : [{ service, rule }]
  })
  const larger = services.filter(({ service }) => isSignInProvider(service))
  const smaller = services.filter(({ service }) => !isSignInProvider(service))
  // The smaller services fold away while every one of them says what Everything else says, and change with it.
  const following = rest !== undefined && smaller.length > 0 && smaller.every(({ rule }) => rule.addAccount === rest.addAccount)

  function choose(match: string, choice: Choice) {
    const carried = match === '*' && following
    onChange(
      rules.map((rule) =>
        rule.match === match || (carried && smaller.some(({ service }) => serviceMatch(service) === rule.match)) ? { ...rule, addAccount: choice === 'add' } : rule,
      ),
    )
  }

  function add() {
    const entry = draft.trim().toLowerCase()
    if (entry === '') {
      setProblem(null)
      return
    }
    if (!isPattern(entry)) {
      setProblem('invalid')
      return
    }
    if (rules.some((rule) => rule.match.toLowerCase() === entry)) {
      setProblem('duplicate')
      return
    }
    const at = rules.findIndex((rule) => rule.match === '*')
    const before = at === -1 ? rules.length : at
    onChange([...rules.slice(0, before), { match: entry, addAccount: true }, ...rules.slice(before)])
    onDraft('')
    setProblem(null)
  }

  const options = [
    { value: 'add' as const, label: t('admin.access.addAccount') },
    { value: 'off' as const, label: t('admin.access.off') },
  ]
  const row = (
    rule: AccessAddRule,
    label: string,
    props: { name?: ReactNode; detail?: ReactNode; held?: string; remove?: { label: string; onRemove: () => void }; below?: ReactNode } = {},
  ) => (
    <ChoiceRow<Choice>
      key={rule.match}
      label={label}
      name={props.name}
      detail={props.detail}
      value={props.held === undefined ? (rule.addAccount ? 'add' : 'off') : 'off'}
      options={options}
      disabled={busy || props.held !== undefined}
      describedBy={props.held}
      remove={props.remove}
      below={props.below}
      onChoose={(choice) => choose(rule.match, choice)}
    />
  )

  const serviceRow = ({ service, rule }: { service: ExternalService; rule: AccessAddRule }) => {
    const reasonId = `${id}-${service}-why`
    const held = service === 'microsoft' && !microsoftReady ? reasonId : undefined
    return row(rule, SERVICE_NAME[service], {
      detail: <ServiceDetail service={service} />,
      held,
      // The sign-in page is set up on Accounts, for every domain at once.
      below: held !== undefined ? <SetUpLine provider="microsoft" id={reasonId} onSetUp={() => void navigate('/accounts')} /> : undefined,
    })
  }

  const message = problem === null ? null : t(problem === 'invalid' ? 'admin.patterns.invalid' : 'admin.access.duplicate')
  const otherDomains = (domains ?? []).map((entry) => entry.domain).filter((name) => name !== domain)

  return (
    <div className="flex flex-col gap-6">
      {own !== undefined && (
        <AccessGroup level="h3" title={t('admin.access.own')}>
          {row(own, t('admin.access.own'), { name: otherDomains.length > 0 ? <span dir="ltr">{otherDomains.join(', ')}</span> : t('admin.access.own') })}
        </AccessGroup>
      )}
      <AccessGroup level="h3" title={t('admin.access.services')}>
        {larger.map(serviceRow)}
        {smaller.length > 0 && (
          <li className="py-2 ps-2">
            <Disclosure
              defaultOpen={!following}
              label={
                <>
                  {smaller.map(({ service }) => SERVICE_NAME[service]).join(', ')}
                  {following && <span className="font-normal"> · {t('admin.access.followsEverythingElse')}</span>}
                </>
              }
            >
              <ul className="-ms-2 flex flex-col divide-y">{smaller.map(serviceRow)}</ul>
            </Disclosure>
          </li>
        )}
      </AccessGroup>
      <div className="flex flex-col">
        <AccessGroup level="h3" title={t('admin.settings.access.entries')} hint={t('admin.access.patternsHint')}>
          {patterns.map((rule) =>
            row(rule, rule.match, {
              name: <EntryName match={rule.match} />,
              remove: { label: t('admin.patterns.remove', { value: rule.match }), onRemove: () => onChange(rules.filter((item) => item.match !== rule.match)) },
            }),
          )}
          {rest !== undefined && row(rest, t('admin.access.everythingElse'))}
        </AccessGroup>
        <EntryField
          label={t('admin.access.add')}
          placeholder={PLAIN_EXAMPLE}
          value={draft}
          problem={message}
          disabled={busy}
          onChange={(value) => {
            onDraft(value)
            setProblem(null)
          }}
          onAdd={add}
        />
      </div>
    </div>
  )
}
