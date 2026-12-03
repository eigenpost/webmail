/**
 * Who may use this webmail, asked as two plain questions: who can sign in, and what accounts they can add. Each
 * answer sets your organization's row and Everything else (and the services while they follow it); see
 * access-answers. Everything finer, a service or an address or domain set apart, is an exception, folded under the
 * answers, since the most specific row covering an address decides; only rows that say something other than
 * Everything else are counted, and an entry that agrees says so. With "Only people you list", the entries are the
 * answer, so they show under it.
 *
 * Answering so the signed-in administrator would be refused adds their address as an exception instead, and says
 * so; an exception that would refuse them names itself and can't be saved. Domains with their own add list are
 * named under the add question, since its answer doesn't reach their people. A service that can't work without its
 * sign-in page set up (Microsoft) is Off and disabled, saying why, with Set up now. One Save stores the rules, and
 * the domains' own lists go back unchanged.
 */
import { Fragment, useId, useState, type ReactNode } from 'react'
import { Link } from 'react-router'
import { listProviders } from '@imapio/api'
import type { AccessRule, AccessSetting, AdminProvider, ExternalService, Setting } from '@imapio/api/types'
import { Notice } from '@imapio/ui/components/notice'
import { AdminLoadError, Disclosure } from '@/sections/admin-shared'
import { SaveButton, SettingCard } from '@/sections/settings-card'
import { same, useSettingSave } from '@/sections/settings-save'
import { ProviderCard, ProviderUnavailable } from '@/sections/outside-accounts'
import { AnswerGroup, ChoiceRow, EntryField, EntryName, LeaveGuard, ServiceDetail, type EntryProblem } from '@/sections/access-rows'
import { EXTERNAL_SERVICES, PLAIN_EXAMPLE, SERVICE_NAME, decide, isBuiltIn, isSignInProvider, serviceMatch } from '@/access-rules'
import { addAnswer, applyAdd, applySignIn, signInAnswer, type AddAnswer, type SignInAnswer } from '@/access-answers'
import { isPattern } from '@/patterns'
import { useAdministratorAddress } from '@/setup/setup-address'
import { useBundled } from '@/app-info-state'
import { domainPath, useDomains } from '@/domains-state'
import { useAdminLoad } from '@/use-admin'
import { useT } from '@/i18n'

/** An exception's one choice: Sign in (which also lets it be added), Add only, or Off. */
type Choice = 'signIn' | 'add' | 'off'

const USES: Record<Choice, Pick<AccessRule, 'signIn' | 'addAccount'>> = {
  signIn: { signIn: true, addAccount: true },
  add: { signIn: false, addAccount: true },
  off: { signIn: false, addAccount: false },
}

/** What a rule chooses; signing in without being added, which an answer can leave, reads as Sign in. */
function choiceOf(rule: AccessRule): Choice {
  if (rule.signIn) return 'signIn'
  return rule.addAccount ? 'add' : 'off'
}

/** Stands in the sentence for the linked domains, so it can be split where they go. */
const DOMAINS_MARK = '\u0000'

/** Whether a service's sign-in page is ready, as far as it matters to its row. */
type Readiness = 'ready' | 'notSetUp' | 'unavailable'

export function AccessCard({ setting, onSaved }: { setting: Setting<AccessSetting>; onSaved: (setting: Setting<AccessSetting>) => void }) {
  const t = useT()
  const id = useId()
  const title = t('admin.access.title')
  const stored = setting.value.rules
  const [rules, setRules] = useState<AccessRule[]>(stored)
  const providers = useAdminLoad(listProviders)
  const { save, busy, error, field, code, clearError } = useSettingSave('access', title, (next) => {
    setRules(next.value.rules)
    onSaved(next)
  })
  const [draft, setDraft] = useState('')
  const [problem, setProblem] = useState<EntryProblem>(null)
  // The address added so the administrator stays signed in, said once under the question.
  const [kept, setKept] = useState<string | null>(null)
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

  const signIn = signInAnswer(rules)
  const adds = addAnswer(rules)
  // These domains' people follow their own add list, not this page's answer.
  const ownLists = (setting.value.domains ?? []).filter((entry) => entry.add !== null).map((entry) => entry.domain)
  const rest = rules.find((rule) => rule.match === '*')
  const patterns = rules.filter((rule) => !isBuiltIn(rule.match))
  const services = EXTERNAL_SERVICES.flatMap((service) => {
    const rule = rules.find((item) => item.match === serviceMatch(service))
    return rule === undefined ? [] : [{ service, rule }]
  })
  // A row is an exception only while it says something other than Everything else; one that agrees changes nothing.
  const differs = (rule: AccessRule) => rest === undefined || rule.signIn !== rest.signIn || rule.addAccount !== rest.addAccount
  // With "Only people you list", the entries are the answer: they show under it, and Exceptions holds the services.
  const listed = signIn === 'listed'
  const count = services.filter(({ rule }) => differs(rule)).length + (listed ? 0 : patterns.filter(differs).length)
  const [open, setOpen] = useState(() => signIn === null || adds === null)

  function change(next: (previous: AccessRule[]) => AccessRule[]) {
    setRules(next)
    if (serverMatch !== null) clearError()
  }

  function answerSignIn(answer: SignInAnswer) {
    let next = applySignIn(rules, answer)
    setKept(null)
    // Rather than refuse the administrator, list them; the answer is still the answer.
    if (canCheck) {
      const after = decide(next, address, 'signIn', ownDomains)
      if (after !== null && !after.allowed && isBuiltIn(next[after.index]?.match ?? '')) {
        const at = next.findIndex((rule) => rule.match === '*')
        const before = at === -1 ? next.length : at
        const existing = next.findIndex((rule) => rule.match.toLowerCase() === address.toLowerCase())
        next =
          existing === -1
            ? [...next.slice(0, before), { match: address.toLowerCase(), ...USES.signIn }, ...next.slice(before)]
            : next.map((rule, index) => (index === existing ? { ...rule, ...USES.signIn } : rule))
        setKept(address)
      }
    }
    change(() => next)
  }

  function answerAdd(answer: AddAnswer) {
    change((previous) => applyAdd(previous, answer))
  }

  function choose(match: string, choice: Choice) {
    change((previous) => previous.map((rule) => (rule.match === match ? { ...rule, ...USES[choice] } : rule)))
  }

  /** Adds what's typed as an exception before Everything else; anything refused stays to be fixed. */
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
    // An exception to "Anyone" is most often someone kept out; otherwise, someone let in.
    const uses = signIn === 'anyone' ? USES.off : USES.signIn
    change((previous) => {
      const at = previous.findIndex((rule) => rule.match === '*')
      const before = at === -1 ? previous.length : at
      return [...previous.slice(0, before), { match: entry, ...uses }, ...previous.slice(before)]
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
  const builtInLocked = locked !== null && isBuiltIn(locked) && !locked.startsWith('service:')

  const row = (rule: AccessRule, label: string, props: { name?: ReactNode; detail?: ReactNode; held?: string; remove?: { label: string; onRemove: () => void }; setUp?: ReactNode } = {}) => {
    const isLocked = locked === rule.match
    return (
      <ChoiceRow<Choice>
        key={rule.match}
        label={label}
        name={props.name}
        detail={props.detail}
        value={props.held === undefined ? choiceOf(rule) : 'off'}
        options={(['signIn', 'add', 'off'] as const).map((value) => ({ value, label: labels[value] }))}
        disabled={busy || props.held !== undefined}
        invalid={isLocked}
        describedBy={[props.held, isLocked ? lockedId : undefined].filter(Boolean).join(' ') || undefined}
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
  const noOrganization = bundled === false ? t('admin.access.noOwnDomains') : undefined
  const entryRows = patterns.map((rule) => {
    let detail: string | undefined
    // Kept from before; adding it again is refused, and Remove clears it.
    if (ownDomains.includes(rule.match.toLowerCase())) detail = t('admin.access.ownAlready')
    else if (!listed && !differs(rule)) detail = t('admin.access.sameAsAnswers')
    return row(rule, rule.match, {
      name: <EntryName match={rule.match} />,
      detail,
      remove: { label: t('admin.patterns.remove', { value: rule.match }), onRemove: () => change((previous) => previous.filter((item) => item.match !== rule.match)) },
    })
  })
  const entryField = (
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
  )
  const setByExceptions = <p className="text-[0.8rem] text-muted-foreground">{t('admin.access.setByExceptions')}</p>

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
        <AnswerGroup<SignInAnswer>
          question={t('admin.access.signInQuestion')}
          value={signIn}
          disabled={busy}
          options={[
            { value: 'organization', label: t('admin.access.answer.organization'), detail: t('admin.access.answer.organizationDetail'), unavailable: noOrganization },
            { value: 'listed', label: t('admin.access.answer.listed'), detail: t('admin.access.answer.listedDetail') },
            { value: 'anyone', label: t('admin.access.answer.anyone'), detail: t('admin.access.answer.anyoneDetail') },
          ]}
          onChoose={answerSignIn}
        >
          {signIn === null && setByExceptions}
          {signIn === 'anyone' && <Notice tone="warning">{t('admin.access.anyoneWarning')}</Notice>}
          {listed && (
            <div className="flex flex-col">
              <ul aria-label={t('admin.access.answer.listed')} className="flex flex-col divide-y border-y">
                {entryRows}
              </ul>
              {entryField}
            </div>
          )}
          {kept !== null && (
            <p role="status" className="text-[0.8rem] text-muted-foreground">
              {t('admin.access.keptYou', { address: kept })}
            </p>
          )}
          {builtInLocked && (
            <p id={lockedId} className="text-sm text-destructive">
              {t('admin.access.locksYouOut', { address: address ?? '' })}
            </p>
          )}
        </AnswerGroup>

        <AnswerGroup<AddAnswer>
          question={t('admin.access.addQuestion')}
          value={adds}
          disabled={busy}
          options={[
            { value: 'any', label: t('admin.access.answer.any'), detail: t('admin.access.answer.anyDetail') },
            { value: 'organization', label: t('admin.access.answer.ownOnly'), unavailable: noOrganization },
            { value: 'nothing', label: t('admin.access.answer.nothing'), detail: t('admin.access.answer.nothingDetail') },
          ]}
          onChoose={answerAdd}
        >
          {adds === null && setByExceptions}
          {ownLists.length > 0 && (
            <p className="text-[0.8rem] text-muted-foreground">
              {/* The sentence in its language, the domains linked where it puts them. */}
              {t('admin.access.ownLists', { domains: DOMAINS_MARK })
                .split(DOMAINS_MARK)
                .map((part, at) => (
                  <Fragment key={at}>
                    {at > 0 &&
                      ownLists.map((domain, index) => (
                        <Fragment key={domain}>
                          {index > 0 && ', '}
                          <Link to={domainPath(domain, 'access')} dir="ltr" className="text-foreground underline underline-offset-4">
                            {domain}
                          </Link>
                        </Fragment>
                      ))}
                    {part}
                  </Fragment>
                ))}
            </p>
          )}
        </AnswerGroup>

        {providers.error !== null && <AdminLoadError error={providers.error} fallback="admin.providers.loadFailed" onRetry={providers.reload} />}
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
                {!listed && entryRows}
              </ul>
              {!listed && entryField}
            </div>
          </div>
        </Disclosure>
      </SettingCard>
    </form>
  )
}
