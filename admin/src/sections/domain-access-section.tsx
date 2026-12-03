/**
 * A domain's Access page, as two questions: where its people may sign in besides its own webmail address, and what
 * accounts they may add. The add answer is Same as Accounts (no list of its own) or one of Accounts' add answers,
 * which gives the domain its own list: that alone decides for its people, even where Accounts says Off. Finer
 * choices, a service or an address or domain, are exceptions folded under it. Both lists are part of the one
 * `access` setting, so a save sends the rules and every other domain back as they are.
 */
import { useId, useState, type ReactNode } from 'react'
import { Link, useNavigate } from 'react-router'
import { XIcon } from 'lucide-react'
import { getSettings, listProviders } from '@imapio/api'
import type { AccessAddRule, AccessDomain, AccessSetting, AdminDomain, ExternalService, Setting, SignInProvider } from '@imapio/api/types'
import { Button } from '@imapio/ui/components/button'
import { Skeleton } from '@imapio/ui/components/skeleton'
import { AdminLoadError, Disclosure, PageHeader } from '@/sections/admin-shared'
import { SaveButton, SettingCard } from '@/sections/settings-card'
import { same, useSettingSave } from '@/sections/settings-save'
import { SetUpLine } from '@/sections/outside-accounts'
import { AnswerGroup, ChoiceRow, EntryField, EntryName, LeaveGuard, ServiceDetail, type EntryProblem } from '@/sections/access-rows'
import { EXTERNAL_SERVICES, PLAIN_EXAMPLE, SERVICE_NAME, isBuiltIn, isSignInProvider, serviceMatch } from '@/access-rules'
import { addAnswer, applyAdd, type AddAnswer } from '@/access-answers'
import { useBundled } from '@/app-info-state'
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

  const bundled = useBundled()
  const accounts = addAnswer(setting.value.rules)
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
    // A first list starts from what Accounts says now, and keeps any exceptions given it earlier in this visit.
    const base = add ?? lastAdd ?? setting.value.rules.filter((rule) => isBuiltIn(rule.match)).map((rule) => ({ match: rule.match, addAccount: rule.addAccount }))
    setAdd(applyAdd(base, next))
  }

  function submit() {
    const entry: AccessDomain = { domain: domain.domain, signInAt, add }
    // A domain with nothing of its own is left out, as if never set.
    const kept = signInAt.length === 0 && add === null ? [] : [entry]
    void save({ rules: setting.value.rules, domains: [...others, ...kept] })
  }

  // Until the providers are known, nothing is held back.
  const ready = (provider: SignInProvider) => providers.data === null || providers.data.some((item) => item.provider === provider && item.configured)
  const signInReady = { google: ready('google'), microsoft: ready('microsoft') }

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
          <SignInAt domain={domain.domain} own={domain.signInAt} addresses={signInAt} draft={addressDraft} onDraft={setAddressDraft} onChange={setSignInAt} busy={busy} />

          <AnswerGroup<AddAnswer | 'same'>
            question={t('admin.domainAccess.addQuestion', { domain: domain.domain })}
            value={answer}
            disabled={busy}
            options={[
              { value: 'same', label: t('admin.domainAccess.same'), detail: accounts === null ? t('admin.domainAccess.accountsMixed') : t('admin.domainAccess.accountsSays', { answer: answerLabel[accounts] }) },
              { value: 'any', label: answerLabel.any, detail: t('admin.access.answer.anyDetail') },
              { value: 'organization', label: answerLabel.organization, unavailable: bundled === false ? t('admin.access.noOwnDomains') : undefined },
              { value: 'nothing', label: answerLabel.nothing, detail: t('admin.access.answer.nothingDetail') },
            ]}
            onChoose={answerAdd}
          >
            {add !== null && (
              <>
                {answer === null && <p className="text-[0.8rem] text-muted-foreground">{t('admin.access.setByExceptions')}</p>}
                <p className="text-sm">{t('admin.domainAccess.instead', { domain: domain.domain })}</p>
                <AddList rules={add} onChange={setAdd} busy={busy} signInReady={signInReady} draft={entryDraft} onDraft={setEntryDraft} />
              </>
            )}
          </AnswerGroup>
        </div>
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
  return (
    <section aria-labelledby={`${id}-title`} className="flex flex-col gap-4">
      <div className="flex flex-col gap-0.5">
        <h2 id={`${id}-title`} className="text-base font-semibold">
          {t('admin.domainAccess.signInQuestion', { domain })}
        </h2>
        {!anywhere && <p className="text-[0.8rem] text-muted-foreground">{t('admin.domainAccess.signInAtDetail')}</p>}
        <Link to="/accounts" className="w-fit text-[0.8rem] underline underline-offset-4">
          {t('admin.domainAccess.whoOnAccounts')}
        </Link>
      </div>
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

/** The domain's own list's exceptions: services and addresses or domains, each Add or Off, folded and counted. */
function AddList({
  rules,
  onChange,
  busy,
  signInReady,
  draft,
  onDraft,
}: {
  rules: AccessAddRule[]
  onChange: (next: AccessAddRule[]) => void
  busy: boolean
  signInReady: Record<SignInProvider, boolean>
  draft: string
  onDraft: (value: string) => void
}) {
  const t = useT()
  const id = useId()
  const navigate = useNavigate()
  const [problem, setProblem] = useState<EntryProblem>(null)

  const rest = rules.find((rule) => rule.match === '*')
  const patterns = rules.filter((rule) => !isBuiltIn(rule.match))
  const services = EXTERNAL_SERVICES.flatMap((service) => {
    const rule = rules.find((item) => item.match === serviceMatch(service))
    return rule === undefined ? [] : [{ service, rule }]
  })
  // A row is an exception only while it says something other than Everything else; one that agrees changes nothing.
  const count = [...patterns, ...services.map(({ rule }) => rule)].filter((rule) => rest === undefined || rule.addAccount !== rest.addAccount).length
  const [open, setOpen] = useState(() => count > 0 || addAnswer(rules) === null)

  function choose(match: string, choice: Choice) {
    onChange(rules.map((rule) => (rule.match === match ? { ...rule, addAccount: choice === 'add' } : rule)))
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
    // An exception to "Any mail account" is most often one kept out; otherwise, one let in.
    const at = rules.findIndex((rule) => rule.match === '*')
    const before = at === -1 ? rules.length : at
    onChange([...rules.slice(0, before), { match: entry, addAccount: rest?.addAccount !== true }, ...rules.slice(before)])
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
    const notReady = isSignInProvider(service) && !signInReady[service]
    // Microsoft's accounts can't be used at all without its sign-in page; Google's still can, with app passwords.
    const held = notReady && service === 'microsoft' ? reasonId : undefined
    return row(rule, SERVICE_NAME[service], {
      detail: <ServiceDetail service={service} />,
      held,
      // The sign-in page is set up on Accounts, for every domain at once.
      below: notReady && isSignInProvider(service) ? <SetUpLine provider={service} id={reasonId} onSetUp={() => void navigate('/accounts')} /> : undefined,
    })
  }

  const message = problem === null ? null : t(problem === 'invalid' ? 'admin.patterns.invalid' : 'admin.access.duplicate')

  return (
    <Disclosure
      open={open}
      onOpenChange={setOpen}
      label={
        <>
          {t('admin.access.exceptions')}
          {count > 0 && <span className="font-normal tabular-nums"> · {count}</span>}
        </>
      }
    >
      <div className="flex flex-col gap-3 pt-2">
        <p className="text-[0.8rem] text-muted-foreground">{t('admin.access.exceptionsHint')}</p>
        <div className="flex flex-col">
          <ul aria-label={t('admin.access.exceptions')} className="flex flex-col divide-y border-y">
            {services.map(serviceRow)}
            {patterns.map((rule) =>
              row(rule, rule.match, {
                name: <EntryName match={rule.match} />,
                detail: rest !== undefined && rule.addAccount === rest.addAccount ? t('admin.access.sameAsAnswers') : undefined,
                remove: { label: t('admin.patterns.remove', { value: rule.match }), onRemove: () => onChange(rules.filter((item) => item.match !== rule.match)) },
              }),
            )}
          </ul>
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
    </Disclosure>
  )
}
