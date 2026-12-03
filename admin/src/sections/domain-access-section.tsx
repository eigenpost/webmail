/**
 * A domain's Access page: where its people may sign in besides its own webmail address, and which accounts they may
 * add. Its add list, once turned on, alone decides for them, even where Accounts says Off; while off, Accounts
 * decides. Both are part of the one `access` setting, so a save sends the rules and every other domain back as they
 * are.
 */
import { useId, useState, type KeyboardEvent, type ReactNode } from 'react'
import { Link } from 'react-router'
import { XIcon } from 'lucide-react'
import { getSettings, listProviders } from '@imapio/api'
import type { AccessAddRule, AccessDomain, AccessSetting, AdminDomain, ExternalService, Setting } from '@imapio/api/types'
import { Button } from '@imapio/ui/components/button'
import { Input } from '@imapio/ui/components/input'
import { Skeleton } from '@imapio/ui/components/skeleton'
import { Switch } from '@imapio/ui/components/switch'
import { UnavailableIf } from '@imapio/ui/components/unavailable'
import { AdminLoadError, Disclosure, Segmented } from '@/sections/admin-shared'
import { SaveButton, SettingCard } from '@/sections/settings-card'
import { same, useSettingSave } from '@/sections/settings-save'
import { EXTERNAL_SERVICES, SERVICE_ADDRESSES, SERVICE_NAME, isSignInProvider } from '@/access-rules'
import { isPattern } from '@/patterns'
import { useDomains, useRouteDomain } from '@/domains-state'
import { useAdminLoad } from '@/use-admin'
import { useT } from '@/i18n'

const isBuiltIn = (match: string) => match === 'own' || match === '*' || match.startsWith('service:')

/** A webmail address as stored: `https://` and a host alone; null when what's typed isn't one. */
function webmailAddress(typed: string): string | null {
  const text = typed.trim().toLowerCase()
  if (text === '') return null
  try {
    const url = new URL(text.includes('://') ? text : `https://${text}`)
    if (url.protocol !== 'https:' || url.hostname === '' || url.pathname !== '/' || url.search !== '' || url.hash !== '') return null
    return url.origin
  } catch {
    // Not an address at all; the field says so.
    return null
  }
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

  if (error !== null) return <AdminLoadError error={error} fallback="admin.settings.loadFailed" onRetry={reload} />
  if (access === null || domain === null) {
    return (
      <div role="status">
        <span className="sr-only">{t('admin.loading')}</span>
        <Skeleton className="h-96 w-full rounded-xl" />
      </div>
    )
  }
  // Keyed by what was saved, so a save starts the card afresh from the answer.
  // As wide as Accounts: a choice stays near its name.
  return <div className="w-full max-w-3xl"><DomainAccessCard key={`${name}-${JSON.stringify(access.value.domains)}`} domain={domain} setting={access} onSaved={setSaved} /></div>
}

function DomainAccessCard({ domain, setting, onSaved }: { domain: AdminDomain; setting: Setting<AccessSetting>; onSaved: (setting: Setting<AccessSetting>) => void }) {
  const t = useT()
  const id = useId()
  const title = t('admin.domainAccess.title')
  const others = (setting.value.domains ?? []).filter((entry) => entry.domain !== domain.domain)
  const stored: AccessDomain = (setting.value.domains ?? []).find((entry) => entry.domain === domain.domain) ?? { domain: domain.domain, signInAt: [], add: null }
  const [signInAt, setSignInAt] = useState<string[]>(stored.signInAt)
  const [add, setAdd] = useState<AccessAddRule[] | null>(stored.add)
  const providers = useAdminLoad(listProviders)
  const { save, busy, error } = useSettingSave('access', title, onSaved)
  const dirty = !same(signInAt, stored.signInAt) || !same(add, stored.add)

  // Turning the list on starts from what Accounts says now, so nothing changes until a row does.
  function turnList(on: boolean) {
    setAdd(on ? setting.value.rules.filter((rule) => isBuiltIn(rule.match)).map((rule) => ({ match: rule.match, addAccount: rule.addAccount })) : null)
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
        if (dirty) submit()
      }}
    >
      <SettingCard id={id} anchor="access" title={title} error={error} footer={<SaveButton busy={busy} dirty={dirty} />} bare>
        <SignInAt own={domain.signInAt} addresses={signInAt} onChange={setSignInAt} busy={busy} />

        <div className="flex flex-col">
          <div className="flex items-center gap-3 pt-5 pb-2">
            <div className="flex min-w-0 flex-1 flex-col gap-0.5">
              <h3 id={`${id}-add`} className="text-sm font-semibold">
                {t('admin.domainAccess.addList')}
              </h3>
              {add === null && (
                <p id={`${id}-add-follows`} className="text-xs text-muted-foreground">
                  {t('admin.domainAccess.follows')}{' '}
                  <Link to="/accounts" className="underline underline-offset-4">
                    {t('admin.section.accounts')}
                  </Link>
                </p>
              )}
            </div>
            <Switch checked={add !== null} disabled={busy} aria-labelledby={`${id}-add`} aria-describedby={add === null ? `${id}-add-follows` : undefined} onCheckedChange={turnList} />
          </div>
          {add !== null && <AddList rules={add} onChange={setAdd} busy={busy} microsoftReady={microsoftReady} />}
        </div>
      </SettingCard>
    </form>
  )
}

/** The domain's own address, and the others its people may sign in at. */
function SignInAt({ own, addresses, onChange, busy }: { own: string; addresses: string[]; onChange: (next: string[]) => void; busy: boolean }) {
  const t = useT()
  const id = useId()
  const [draft, setDraft] = useState('')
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
    setDraft('')
    setProblem(null)
  }

  function onKeyDown(event: KeyboardEvent<HTMLInputElement>) {
    if (event.key !== 'Enter') return
    // Enter adds what's typed and never saves the card.
    event.preventDefault()
    add()
  }

  const message = problem === null ? null : t(problem === 'invalid' ? 'admin.domainAccess.addressInvalid' : 'admin.access.duplicate')
  return (
    <div className="flex flex-col">
      <h3 id={`${id}-title`} className="pb-2 text-sm font-semibold">
        {t('admin.domainAccess.signInAt')}
      </h3>
      <ul aria-labelledby={`${id}-title`} className="flex flex-col divide-y border-y">
        {anywhere ? (
          <li id={`${id}-anywhere`} className="py-3 text-sm text-muted-foreground">
            {t('admin.domainAccess.anywhere')}
          </li>
        ) : (
          <Line action={<span className="px-1 text-xs text-muted-foreground">{t('admin.domainAccess.own')}</span>}>{own}</Line>
        )}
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
        <li className="flex flex-col gap-1.5 py-3">
          <div className="flex gap-2">
            <Input
              dir="ltr"
              autoComplete="off"
              autoCapitalize="none"
              spellCheck={false}
              disabled={busy || anywhere}
              placeholder="https://mail.example.com"
              className="min-w-0 flex-1 font-mono"
              value={draft}
              aria-label={t('admin.domainAccess.addAddress')}
              aria-invalid={problem !== null}
              aria-describedby={[anywhere ? `${id}-anywhere` : null, message === null ? null : `${id}-entry`].filter(Boolean).join(' ') || undefined}
              onChange={(event) => {
                setDraft(event.target.value)
                setProblem(null)
              }}
              onKeyDown={onKeyDown}
              // What's typed and left counts, so Save never drops it silently.
              onBlur={() => {
                if (draft.trim() !== '') add()
              }}
            />
            <UnavailableIf reason={anywhere ? t('admin.domainAccess.anywhere') : draft.trim() === '' ? t('admin.patterns.typeFirst') : undefined}>
              <Button type="button" variant="outline" disabled={busy} onClick={add}>
                {t('admin.patterns.add')}
              </Button>
            </UnavailableIf>
          </div>
          {message !== null && (
            <p id={`${id}-entry`} role="alert" className="text-sm text-destructive">
              {message}
            </p>
          )}
        </li>
      </ul>
    </div>
  )
}

function Line({ action, children }: { action: ReactNode; children: ReactNode }) {
  return (
    <li className="flex items-center gap-2 py-2.5">
      <span dir="ltr" className="min-w-0 flex-1 font-mono text-xs break-all">
        {children}
      </span>
      {action}
    </li>
  )
}

type Choice = 'add' | 'off'

/** The domain's own add list: the same rows as Accounts, each Add or Off. */
function AddList({ rules, onChange, busy, microsoftReady }: { rules: AccessAddRule[]; onChange: (next: AccessAddRule[]) => void; busy: boolean; microsoftReady: boolean }) {
  const t = useT()
  const id = useId()
  const [draft, setDraft] = useState('')
  const [problem, setProblem] = useState<'invalid' | 'duplicate' | null>(null)

  const own = rules.find((rule) => rule.match === 'own')
  const rest = rules.find((rule) => rule.match === '*')
  const patterns = rules.filter((rule) => !isBuiltIn(rule.match))
  const services = EXTERNAL_SERVICES.flatMap((service) => {
    const rule = rules.find((item) => item.match === `service:${service}`)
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
        rule.match === match || (carried && smaller.some(({ service }) => `service:${service}` === rule.match)) ? { ...rule, addAccount: choice === 'add' } : rule,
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
    setDraft('')
    setProblem(null)
  }

  function onKeyDown(event: KeyboardEvent<HTMLInputElement>) {
    if (event.key !== 'Enter') return
    event.preventDefault()
    add()
  }

  const row = (rule: AccessAddRule, label: string, props: { name?: ReactNode; detail?: ReactNode; held?: string; action?: ReactNode } = {}) => (
    <AddRow key={rule.match} label={label} rule={rule} disabled={busy} onChoose={(choice) => choose(rule.match, choice)} {...props} />
  )
  const message = problem === null ? null : t(problem === 'invalid' ? 'admin.patterns.invalid' : 'admin.access.duplicate')

  const serviceRow = ({ service, rule }: { service: ExternalService; rule: AccessAddRule }) => {
    const reasonId = `${id}-${service}-why`
    const held = service === 'microsoft' && !microsoftReady ? reasonId : undefined
    return row(rule, SERVICE_NAME[service], {
      detail: (
        <>
          <span dir="ltr">{SERVICE_ADDRESSES[service]}</span>
          {held !== undefined && (
            <span id={reasonId} className="block">
              {t('admin.access.needsMicrosoft')}
            </span>
          )}
        </>
      ),
      held,
    })
  }

  return (
    <ul aria-label={t('admin.domainAccess.addList')} className="flex flex-col divide-y border-y">
      {own !== undefined && row(own, t('admin.access.own'))}
      {larger.map(serviceRow)}
      {smaller.length > 0 && (
        <li className="py-2">
          <Disclosure
            defaultOpen={!following}
            label={
              <>
                {smaller.map(({ service }) => SERVICE_NAME[service]).join(', ')}
                {following && <span className="font-normal"> · {t('admin.access.followsEverythingElse')}</span>}
              </>
            }
          >
            <ul className="flex flex-col divide-y">{smaller.map(serviceRow)}</ul>
          </Disclosure>
        </li>
      )}
      {patterns.map((rule) =>
        row(rule, rule.match, {
          name: (
            <span dir="ltr" className="font-mono text-xs break-all">
              {rule.match}
            </span>
          ),
          action: (
            <Button
              type="button"
              variant="ghost"
              size="icon-sm"
              className="text-muted-foreground hover:text-foreground pointer-coarse:size-11"
              disabled={busy}
              aria-label={t('admin.patterns.remove', { value: rule.match })}
              onClick={() => onChange(rules.filter((item) => item.match !== rule.match))}
            >
              <XIcon />
            </Button>
          ),
        }),
      )}
      <li className="flex flex-col gap-1.5 py-3">
        <div className="flex gap-2">
          <Input
            dir="ltr"
            autoComplete="off"
            autoCapitalize="none"
            spellCheck={false}
            disabled={busy}
            placeholder="example.com, *.example.org, alice@example.net"
            className="min-w-0 flex-1 font-mono"
            value={draft}
            aria-label={t('admin.access.add')}
            aria-invalid={problem !== null}
            aria-describedby={message === null ? undefined : `${id}-entry`}
            onChange={(event) => {
              setDraft(event.target.value)
              setProblem(null)
            }}
            onKeyDown={onKeyDown}
            onBlur={() => {
              if (draft.trim() !== '') add()
            }}
          />
          <UnavailableIf reason={draft.trim() === '' ? t('admin.patterns.typeFirst') : undefined}>
            <Button type="button" variant="outline" disabled={busy} onClick={add}>
              {t('admin.patterns.add')}
            </Button>
          </UnavailableIf>
        </div>
        {message !== null && (
          <p id={`${id}-entry`} role="alert" className="text-sm text-destructive">
            {message}
          </p>
        )}
      </li>
      {rest !== undefined && row(rest, t('admin.access.everythingElse'), { name: t('admin.access.anyOther') })}
    </ul>
  )
}

function AddRow({
  label,
  name,
  detail,
  rule,
  disabled,
  held,
  action,
  onChoose,
}: {
  label: string
  name?: ReactNode
  detail?: ReactNode
  rule: AccessAddRule
  disabled: boolean
  /** Off and held, by the element that says why. */
  held?: string
  action?: ReactNode
  onChoose: (choice: Choice) => void
}) {
  const t = useT()
  return (
    <li className="flex flex-wrap items-center gap-x-1 gap-y-2 py-3">
      <div className="flex min-w-0 flex-1 basis-48 flex-col gap-0.5 pe-2 text-sm">
        <span className="font-medium break-words">{name ?? label}</span>
        {detail !== undefined && <span className="text-xs break-words text-muted-foreground">{detail}</span>}
      </div>
      <div className="flex items-center gap-1">
        <Segmented<Choice>
          label={label}
          value={held === undefined ? (rule.addAccount ? 'add' : 'off') : 'off'}
          disabled={disabled || held !== undefined}
          describedBy={held}
          options={[
            { value: 'add', label: t('admin.access.addAccount') },
            { value: 'off', label: t('admin.access.off') },
          ]}
          onChange={onChoose}
        />
        <span className="flex w-8 shrink-0 justify-center">{action}</span>
      </div>
    </li>
  )
}
