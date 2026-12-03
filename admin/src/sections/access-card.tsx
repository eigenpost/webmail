/**
 * Who may use this webmail: one row per outside service, per address or domain added, and Everything else, each
 * choosing Sign in (and be added), Add (only) or Off. Your domains aren't shown: they are who this webmail is for,
 * and their rule stays as stored. The most specific row covering an address decides, so what a row says is what
 * happens. One Save stores every row, and the domains' own lists go back unchanged.
 *
 * "Only your domains can sign in" moves every other row off Sign in and holds it there; it is read from the rows,
 * never stored. Domains with their own add list are named under it, since this page's Add doesn't reach their
 * people. A row whose service can't work without its sign-in page set up (Microsoft) is Off and disabled, saying
 * why, with Set up now; Google works with app passwords meanwhile, so its row only says so. The smaller services
 * fold away while they follow Everything else. A change that would refuse the signed-in administrator names the
 * row that would, and can't be saved.
 */
import { Fragment, useId, useState, type ReactNode } from 'react'
import { Link } from 'react-router'
import { listProviders } from '@imapio/api'
import type { AccessRule, AccessSetting, AdminProvider, ExternalService, Setting } from '@imapio/api/types'
import { Switch } from '@imapio/ui/components/switch'
import { AdminLoadError, Disclosure } from '@/sections/admin-shared'
import { SaveButton, SettingCard } from '@/sections/settings-card'
import { same, useSettingSave } from '@/sections/settings-save'
import { ProviderCard, ProviderUnavailable } from '@/sections/outside-accounts'
import { AccessGroup, ChoiceRow, EntryField, EntryName, LeaveGuard, ServiceDetail, type EntryProblem } from '@/sections/access-rows'
import { EXTERNAL_SERVICES, PLAIN_EXAMPLE, SERVICE_NAME, decide, isBuiltIn, isSignInProvider, serviceMatch } from '@/access-rules'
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

const sameUses = (a: AccessRule, b: AccessRule) => a.signIn === b.signIn && a.addAccount === b.addAccount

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
  const [problem, setProblem] = useState<EntryProblem>(null)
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
  const lockedId = `${id}-locked`

  let reason: string | undefined
  if (draft.trim() !== '') reason = t('admin.access.entryPending')
  else if (lockedMatch !== null) reason = t('admin.settings.locksYouOut')

  // These domains' people follow their own add list, not this page's Add.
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

  function readiness(service: ExternalService): { state: Readiness; provider?: AdminProvider } {
    // Until the providers are known, nothing is held back.
    if (!isSignInProvider(service) || providers.data === null) return { state: 'ready' }
    const provider = providers.data.find((item) => item.provider === service)
    if (provider === undefined) return { state: 'unavailable' }
    return { state: provider.configured ? 'ready' : 'notSetUp', provider }
  }

  const labels: Record<Choice, string> = { signIn: t('admin.access.signIn'), add: t('admin.access.addAccount'), off: t('admin.access.off') }
  const onlyOwnId = `${id}-only-own`

  const row = (rule: AccessRule, label: string, props: { name?: ReactNode; detail?: ReactNode; held?: string; remove?: { label: string; onRemove: () => void }; setUp?: ReactNode } = {}) => {
    const isLocked = locked === rule.match
    const signInHeld = onlyOwn && rule.match !== 'own' ? onlyOwnId : undefined
    return (
      <ChoiceRow<Choice>
        key={rule.match}
        label={label}
        name={props.name}
        detail={props.detail}
        value={props.held === undefined ? choiceOf(rule) : 'off'}
        options={(['signIn', 'add', 'off'] as const).map((value) => ({ value, label: labels[value], disabled: value === 'signIn' && signInHeld !== undefined }))}
        disabled={busy || props.held !== undefined}
        invalid={isLocked}
        describedBy={[props.held ?? signInHeld, isLocked ? lockedId : undefined].filter(Boolean).join(' ') || undefined}
        remove={props.remove}
        below={
          <>
            {isLocked && (
              <p id={lockedId} className="text-sm text-destructive">
                {t('admin.access.locksYouOut', { address: address ?? '' })}
              </p>
            )}
            {props.setUp}
          </>
        }
        onChoose={(choice) => choose(rule.match, choice)}
      />
    )
  }

  const serviceRow = ({ service, rule }: { service: ExternalService; rule: AccessRule }) => {
    const reasonId = `${id}-${service}-why`
    const { state, provider } = readiness(service)
    let setUp: ReactNode = null
    if (provider !== undefined) setUp = <ProviderCard settings={provider} reloading={providers.loading} onChanged={providers.reload} reasonId={reasonId} />
    else if (state === 'unavailable' && isSignInProvider(service)) setUp = <ProviderUnavailable provider={service} reasonId={reasonId} />
    // Microsoft's accounts can't be used at all without its sign-in page; Google's still can, with app passwords.
    const held = state !== 'ready' && service === 'microsoft' ? reasonId : undefined
    return row(rule, SERVICE_NAME[service], { detail: <ServiceDetail service={service} />, held, setUp })
  }

  const message = problem === null ? null : t(problem === 'invalid' ? 'admin.patterns.invalid' : problem === 'own' ? 'admin.access.ownAlready' : 'admin.access.duplicate')
  const onlyOwnReason = bundled === false ? t('admin.access.noOwnDomains') : undefined

  return (
    <form
      noValidate
      onSubmit={(event) => {
        event.preventDefault()
        // The sign-in set-up's form, in its dialog, submits through here too; only this page's Save saves it.
        if (event.target !== event.currentTarget) return
        if (dirty && reason === undefined) void save({ rules, domains: setting.value.domains ?? [] })
      }}
    >
      <LeaveGuard dirty={dirty && !busy} />
      <SettingCard id={id} anchor="access" title={title} error={serverMatch === null ? error : null} footer={<SaveButton busy={busy} dirty={dirty} reason={reason} />} bare>
        <div className="flex flex-col gap-3">
          <div className="flex items-center gap-3">
            <div className="flex min-w-0 flex-1 flex-col gap-0.5 text-sm">
              <span id={onlyOwnId} className="font-medium">
                {t('admin.access.onlyOwn')}
              </span>
              {onlyOwnReason !== undefined && (
                <span id={`${onlyOwnId}-why`} className="text-[0.8rem] text-muted-foreground">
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
          {ownLists.length > 0 && (
            <p className="text-sm">
              <span className="text-muted-foreground">{t('admin.access.ownListsAt')}</span>{' '}
              {ownLists.map((domain, index) => (
                <Fragment key={domain}>
                  {index > 0 && ', '}
                  <Link to={domainPath(domain, 'access')} dir="ltr" className="underline underline-offset-4">
                    {domain}
                  </Link>
                </Fragment>
              ))}
            </p>
          )}
        </div>

        {providers.error !== null && <AdminLoadError error={providers.error} fallback="admin.providers.loadFailed" onRetry={providers.reload} />}
        <AccessGroup title={t('admin.access.services')}>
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

        <AccessGroup title={t('admin.settings.access.entries')} hint={t('admin.access.patternsHint')}>
          {patterns.map((rule) =>
            row(rule, rule.match, {
              name: <EntryName match={rule.match} />,
              // Kept from before; adding it again is refused, and Remove clears it.
              detail: ownDomains.includes(rule.match.toLowerCase()) ? t('admin.access.ownAlready') : undefined,
              remove: { label: t('admin.patterns.remove', { value: rule.match }), onRemove: () => change((previous) => previous.filter((item) => item.match !== rule.match)) },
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
            setDraft(value)
            setProblem(null)
          }}
          onAdd={add}
        />
      </SettingCard>
    </form>
  )
}
