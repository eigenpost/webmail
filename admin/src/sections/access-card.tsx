/**
 * Who may use this webmail: one row for this install's own domains, one per outside service, one per address or
 * domain added, then everything else, each choosing Sign in (and be added), Add (only) or Off. Your domains have
 * no choice: they are who this webmail is for. The most specific row covering an address decides, so what a row
 * says is what happens. One Save stores every row.
 *
 * "Only your domains can sign in" moves every other row off Sign in and holds it there; it is read from the rows,
 * never stored. A row whose service can't work without its sign-in page set up (Microsoft) is Off and disabled,
 * saying why, with Set up now; Google works with app passwords meanwhile, so its row only says so. The smaller
 * services fold away while they follow Everything else. A change that would refuse the signed-in administrator
 * names the row that would, and can't be saved.
 */
import { useId, useState, type KeyboardEvent, type ReactNode } from 'react'
import { Link } from 'react-router'
import { XIcon } from 'lucide-react'
import { listProviders } from '@imapio/api'
import type { AccessRule, AccessSetting, AdminProvider, ExternalService, Setting } from '@imapio/api/types'
import { Button } from '@imapio/ui/components/button'
import { Input } from '@imapio/ui/components/input'
import { Switch } from '@imapio/ui/components/switch'
import { UnavailableIf } from '@imapio/ui/components/unavailable'
import { AdminLoadError, Disclosure, Segmented } from '@/sections/admin-shared'
import { SaveButton, SettingCard } from '@/sections/settings-card'
import { same, useSettingSave } from '@/sections/settings-save'
import { ProviderCard, ProviderUnavailable } from '@/sections/outside-accounts'
import { EXTERNAL_SERVICES, SERVICE_ADDRESSES, SERVICE_NAME, decide, isSignInProvider } from '@/access-rules'
import { isPattern } from '@/patterns'
import { useAdministratorAddress } from '@/setup/setup-address'
import { useBundled } from '@/app-info-state'
import { domainPath, useDomains } from '@/domains-state'
import { useAdminLoad } from '@/use-admin'
import { useT } from '@/i18n'

/** A row's one choice: Sign in (which also lets it be added), Add only, or Off. */
type Choice = 'signIn' | 'add' | 'off'

const USES: Record<Choice, Pick<AccessRule, 'signIn' | 'addAccount'>> = {
  signIn: { signIn: true, addAccount: true },
  add: { signIn: false, addAccount: true },
  off: { signIn: false, addAccount: false },
}

/** What a rule chooses; a stored sign-in without adding, which no choice gives, shows nothing chosen. */
function choiceOf(rule: AccessRule): Choice | null {
  if (rule.signIn) return rule.addAccount ? 'signIn' : null
  return rule.addAccount ? 'add' : 'off'
}

const serviceMatch = (service: ExternalService) => `service:${service}`
const isBuiltIn = (match: string) => match === 'own' || match === '*' || match.startsWith('service:')
const sameUses = (a: AccessRule, b: AccessRule) => a.signIn === b.signIn && a.addAccount === b.addAccount

/** What an entry looks like. */
const PLAIN_EXAMPLE = 'example.com, *.example.org, alice@example.net'

/** Every row but your domains refuses sign-in: what "Only your domains can sign in" reads from the rows. */
function onlyOwnSignIn(rules: readonly AccessRule[]): boolean {
  return rules.some((rule) => rule.match === 'own') && rules.every((rule) => rule.match === 'own' || !rule.signIn)
}

/** Whether a service's sign-in page is ready, as far as it matters to its row. */
type Readiness = 'ready' | 'notSetUp' | 'unavailable'

export function AccessCard({ setting, onSaved }: { setting: Setting<AccessSetting>; onSaved: (setting: Setting<AccessSetting>) => void }) {
  const t = useT()
  const id = useId()
  const title = t('admin.access.title')
  const stored = setting.value.rules
  const [rules, setRules] = useState<AccessRule[]>(stored)
  const [onlyOwn, setOnlyOwn] = useState(() => onlyOwnSignIn(stored))
  const providers = useAdminLoad(listProviders)
  const { save, busy, error, field, code, clearError } = useSettingSave('access', title, (next) => {
    setRules(next.value.rules)
    onSaved(next)
  })
  const [draft, setDraft] = useState('')
  const [problem, setProblem] = useState<'invalid' | 'duplicate' | 'own' | null>(null)
  const dirty = !same(rules, stored)

  const domains = useDomains().data
  const bundled = useBundled()
  const address = useAdministratorAddress(null)
  const ownDomains = bundled === true ? (domains ?? []).map((entry) => entry.domain) : []
  // Only once it is known who the administrator is and which domains are this install's.
  const canCheck = address !== null && address !== '' && bundled !== undefined && !(bundled && domains === null)
  const decided = canCheck ? decide(rules, address, 'signIn', ownDomains) : null
  const lockedMatch = decided !== null && !decided.allowed ? (rules[decided.index]?.match ?? null) : null
  // The server's own check names the rule by its place in what was sent, which is still what is shown.
  const serverIndex = error !== null && code === 'signin_locks_you_out' ? /^rules\[(\d+)\]$/.exec(field ?? '')?.[1] : undefined
  const serverMatch = serverIndex === undefined ? null : (rules[Number(serverIndex)]?.match ?? null)
  const locked = lockedMatch ?? serverMatch
  const lockedText = t('admin.access.locksYouOut', { address: address ?? '' })

  let reason: string | undefined
  if (problem === 'invalid') reason = t('admin.patterns.fixEntry')
  else if (lockedMatch !== null) reason = t('admin.settings.locksYouOut')

  // These domains' people follow their own add list, not this card's Add.
  const ownLists = (setting.value.domains ?? []).filter((entry) => entry.add !== null).map((entry) => entry.domain)
  const own = rules.find((rule) => rule.match === 'own')
  const rest = rules.find((rule) => rule.match === '*')
  const patterns = rules.filter((rule) => !isBuiltIn(rule.match))
  const services = EXTERNAL_SERVICES.flatMap((service) => {
    const rule = rules.find((item) => item.match === serviceMatch(service))
    return rule === undefined ? [] : [{ service, rule }]
  })
  const larger = services.filter(({ service }) => isSignInProvider(service))
  const smaller = services.filter(({ service }) => !isSignInProvider(service))
  // The smaller services follow Everything else while every one of them matches it.
  const following = rest !== undefined && smaller.length > 0 && smaller.every(({ rule }) => sameUses(rule, rest))

  function change(next: (previous: AccessRule[]) => AccessRule[]) {
    setRules(next)
    if (serverMatch !== null) clearError()
  }

  function choose(match: string, choice: Choice) {
    change((previous) => {
      const carried = match === '*' && following
      return previous.map((rule) => {
        if (rule.match === match) return { ...rule, ...USES[choice] }
        // Folded under "Same as Everything else", the smaller services change with it.
        if (carried && smaller.some(({ service }) => serviceMatch(service) === rule.match)) return { ...rule, ...USES[choice] }
        return rule
      })
    })
  }

  function chooseOnlyOwn(on: boolean) {
    setOnlyOwn(on)
    // Whoever could sign in can still be added.
    if (on) change((previous) => previous.map((rule) => (rule.match === 'own' || !rule.signIn ? rule : { ...rule, ...USES.add })))
  }

  /** Adds what's typed as a row before Everything else, signing in and adding; anything refused stays to be fixed. */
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
    if (ownDomains.includes(entry)) {
      setProblem('own')
      return
    }
    change((previous) => {
      const at = previous.findIndex((rule) => rule.match === '*')
      const before = at === -1 ? previous.length : at
      return [...previous.slice(0, before), { match: entry, signIn: !onlyOwn, addAccount: true }, ...previous.slice(before)]
    })
    setDraft('')
    setProblem(null)
  }

  function onKeyDown(event: KeyboardEvent<HTMLInputElement>) {
    if (event.key !== 'Enter') return
    // Enter adds what's typed and never saves the card.
    event.preventDefault()
    add()
  }

  function readiness(service: ExternalService): { state: Readiness; provider?: AdminProvider } {
    // Until the providers are known, nothing is held back.
    if (!isSignInProvider(service) || providers.data === null) return { state: 'ready' }
    const provider = providers.data.find((item) => item.provider === service)
    if (provider === undefined) return { state: 'unavailable' }
    return { state: provider.configured ? 'ready' : 'notSetUp', provider }
  }

  const onlyOwnId = `${id}-only-own`
  const row = (rule: AccessRule, label: string, props: Partial<RowProps> = {}) => (
    <AccessRow
      key={rule.match}
      label={label}
      name={label}
      rule={rule}
      onChoose={(choice) => choose(rule.match, choice)}
      locked={locked === rule.match ? lockedText : null}
      disabled={busy}
      signInHeld={onlyOwn && rule.match !== 'own' ? onlyOwnId : undefined}
      {...props}
    />
  )

  const serviceRow = ({ service, rule }: { service: ExternalService; rule: AccessRule }) => {
    const name = SERVICE_NAME[service]
    const reasonId = `${id}-${service}-why`
    const { state, provider } = readiness(service)
    let setUp: ReactNode = null
    if (provider !== undefined) setUp = <ProviderCard settings={provider} reloading={providers.loading} onChanged={providers.reload} reasonId={reasonId} />
    else if (state === 'unavailable' && isSignInProvider(service)) setUp = <ProviderUnavailable provider={service} reasonId={reasonId} />
    // Microsoft's accounts can't be used at all without its sign-in page; Google's still can, with app passwords.
    const held = state !== 'ready' && service === 'microsoft' ? reasonId : undefined
    return row(rule, name, {
      detail: (
        <>
          <span dir="ltr">{SERVICE_ADDRESSES[service]}</span>
          {isSignInProvider(service) && <> {t('admin.external.hosted', { provider: name })}</>}
        </>
      ),
      held,
      children: setUp,
    })
  }

  const message = problem === null ? null : t(problem === 'invalid' ? 'admin.patterns.invalid' : problem === 'own' ? 'admin.access.ownAlready' : 'admin.access.duplicate')
  let onlyOwnReason: string | undefined
  if (bundled === false) onlyOwnReason = t('admin.access.noOwnDomains')

  return (
    <form
      noValidate
      onSubmit={(event) => {
        event.preventDefault()
        // The sign-in set-up's form, in its dialog, submits through here too; only this card's Save saves it.
        if (event.target !== event.currentTarget) return
        if (dirty && reason === undefined) void save({ rules, domains: setting.value.domains ?? [] })
      }}
    >
      <SettingCard
        id={id}
        anchor="access"
        title={title}
        error={serverMatch === null ? error : null}
        footer={<SaveButton busy={busy} dirty={dirty} reason={reason} />}
      >
        <div className="flex items-center gap-3 rounded-lg bg-muted/50 px-4 py-3">
          <div className="flex min-w-0 flex-1 flex-col gap-0.5 text-sm">
            <span id={onlyOwnId} className="font-medium">
              {t('admin.access.onlyOwn')}
            </span>
            {onlyOwnReason !== undefined && (
              <span id={`${onlyOwnId}-why`} className="text-xs text-muted-foreground">
                {onlyOwnReason}
              </span>
            )}
          </div>
          <Switch
            checked={onlyOwn && own !== undefined}
            disabled={busy || own === undefined}
            aria-labelledby={onlyOwnId}
            aria-describedby={onlyOwnReason === undefined ? undefined : `${onlyOwnId}-why`}
            onCheckedChange={chooseOnlyOwn}
          />
        </div>

        <div className="flex flex-col">
          {own !== undefined && (
            <ul className="flex flex-col divide-y border-y">
              {row(own, t('admin.access.own'), {
                detail: domains !== null && domains.length > 0 ? <span dir="ltr">{domains.map((entry) => entry.domain).join(', ')}</span> : undefined,
                fixed: true,
              })}
            </ul>
          )}

          <Heading id={`${id}-services`}>{t('admin.access.services')}</Heading>
          {providers.error !== null && <AdminLoadError error={providers.error} fallback="admin.providers.loadFailed" onRetry={providers.reload} />}
          <ul aria-labelledby={`${id}-services`} className="flex flex-col divide-y border-t">
            {larger.map(serviceRow)}
            {smaller.length > 0 && (
              <li className="px-4 py-2">
                <Disclosure
                  defaultOpen={!following}
                  label={
                    <>
                      {smaller.map(({ service }) => SERVICE_NAME[service]).join(', ')}
                      {following && <span className="font-normal"> · {t('admin.access.followsEverythingElse')}</span>}
                    </>
                  }
                >
                  <ul className="-mx-4 flex flex-col divide-y">{smaller.map(serviceRow)}</ul>
                </Disclosure>
              </li>
            )}
          </ul>

          <Heading id={`${id}-patterns`} hint={t('admin.access.patternsHint')}>
            {t('admin.settings.access.entries')}
          </Heading>
          <ul aria-labelledby={`${id}-patterns`} className="flex flex-col divide-y border-t">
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
                    onClick={() => change((previous) => previous.filter((item) => item.match !== rule.match))}
                  >
                    <XIcon />
                  </Button>
                ),
              }),
            )}
            <li className="flex flex-col gap-1.5 px-4 py-3">
              <div className="flex gap-2">
                <Input
                  dir="ltr"
                  autoComplete="off"
                  autoCapitalize="none"
                  spellCheck={false}
                  disabled={busy}
                  placeholder={PLAIN_EXAMPLE}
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
                  // What's typed and left counts, so Save never drops it silently.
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
          </ul>

          {rest !== undefined && (
            <>
              <Heading>{t('admin.access.everythingElse')}</Heading>
              <ul className="flex flex-col divide-y border-y">{row(rest, t('admin.access.everythingElse'), { name: t('admin.access.anyOther') })}</ul>
            </>
          )}
          {ownLists.length > 0 && (
            <p className="px-4 pt-3 text-sm text-muted-foreground">
              {t('admin.access.ownListsAt')}{' '}
              {ownLists.map((domain, index) => (
                <span key={domain}>
                  {index > 0 && ', '}
                  <Link to={domainPath(domain, 'access')} dir="ltr" className="text-foreground underline underline-offset-4">
                    {domain}
                  </Link>
                </span>
              ))}
            </p>
          )}
        </div>
      </SettingCard>
    </form>
  )
}

const ACTION = 'flex w-8 shrink-0 justify-center'

function Heading({ id, hint, children }: { id?: string; hint?: string; children: ReactNode }) {
  return (
    <div className="flex flex-col gap-0.5 px-4 pt-5 pb-2">
      <h3 id={id} className="text-sm font-semibold">
        {children}
      </h3>
      {hint !== undefined && <p className="text-xs text-muted-foreground">{hint}</p>}
    </div>
  )
}

interface RowProps {
  /** The row's name in words, for its choice's name. */
  label: string
  /** The row's name as shown. */
  name: ReactNode
  /** A line under the name: the domains it covers. */
  detail?: ReactNode
  rule: AccessRule
  onChoose: (choice: Choice) => void
  /** This row would refuse the signed-in administrator: the line saying so. */
  locked: string | null
  disabled: boolean
  /** Off and held, by the element that says why (a service that needs its set-up). */
  held?: string
  /** Sign in held back, by the element that says why ("Only your domains can sign in"). */
  signInHeld?: string
  /** Shown, not chosen: your domains. */
  fixed?: boolean
  /** After the choice: Remove. */
  action?: ReactNode
  /** Under the row: a provider's sign-in set-up. */
  children?: ReactNode
}

/** One row: its name and what it covers, its choice beside it (under it when narrow), and anything it holds. */
function AccessRow({ label, name, detail, rule, onChoose, locked, disabled, held, signInHeld, fixed = false, action, children }: RowProps) {
  const t = useT()
  const id = useId()
  const lockedId = `${id}-locked`
  const labels: Record<Choice, string> = {
    signIn: t('admin.access.signIn'),
    add: t('admin.access.addAccount'),
    off: t('admin.access.off'),
  }
  const choice = held === undefined ? choiceOf(rule) : 'off'
  return (
    <li className="flex flex-col gap-2 px-4 py-3">
      <div className="flex flex-wrap items-center gap-x-1 gap-y-2">
        <div className="flex min-w-0 flex-1 basis-48 flex-col gap-0.5 pe-2 text-sm">
          <span className="font-medium break-words">{name}</span>
          {detail !== undefined && <span className="text-xs break-words text-muted-foreground">{detail}</span>}
        </div>
        <div className="flex items-center gap-1">
          {fixed ? (
            <span className="px-3 text-sm text-muted-foreground">{choice === null ? null : labels[choice]}</span>
          ) : (
            <Segmented<Choice>
              label={label}
              value={choice}
              disabled={disabled || held !== undefined}
              invalid={locked !== null}
              describedBy={[held ?? signInHeld, locked !== null ? lockedId : undefined].filter(Boolean).join(' ') || undefined}
              options={(['signIn', 'add', 'off'] as const).map((value) => ({
                value,
                label: labels[value],
                disabled: value === 'signIn' && signInHeld !== undefined,
              }))}
              onChange={onChoose}
            />
          )}
          <span className={ACTION}>{action}</span>
        </div>
      </div>
      {locked !== null && (
        <p id={lockedId} className="text-sm text-destructive">
          {locked}
        </p>
      )}
      {children}
    </li>
  )
}
