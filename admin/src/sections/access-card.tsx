/**
 * Who may use this webmail, as two plain questions: who can sign in, and what accounts they can add. Each answer
 * sets your organization's row and Everything else (see access-answers); under each question one list names what
 * differs from its answer. Who signs in offers the organization with people listed beside it as an answer of its
 * own, and Only people you list; either shows the people listed. The add question's narrower answers offer an
 * allowlist to tick. Blocking is the Blocklist page's; what older rules refuse for one question still shows here
 * while it holds something. An address, a domain, or a service by name
 * goes on a list; a service also covers the domains it hosts. These are the defaults: a domain's own page can change
 * what its people add and where they sign in, and the page says so.
 *
 * Answering so the signed-in administrator would be refused adds their address to the sign-in list instead, and
 * says so; a list entry that would refuse them says it and holds Save. Whether Microsoft accounts can connect at all
 * is the sign-in providers' business: the add question says so while Microsoft sign-in isn't set up. One Save
 * stores the rules, and the domains' own lists go back unchanged.
 */
import { Fragment, useId, useState } from 'react'
import { Link } from 'react-router'
import { listProviders } from '@imapio/api'
import type { AccessRule, AccessSetting, Setting } from '@imapio/api/types'
import { Notice } from '@imapio/ui/components/notice'
import { SaveButton, SettingCard } from '@/sections/settings-card'
import { same, useSettingSave } from '@/sections/settings-save'
import { AnswerGroup, EntryField, EntryList, EntryName, LeaveGuard, ListOption, ServiceDetail, type EntryProblem, type ListEntry } from '@/sections/access-rows'
import { SERVICE_NAME, decide, isBuiltIn, serviceOfMatch, typedMatch } from '@/access-rules'
import { addAnswer, addToList, applyAdd, applySignIn, listOf, reanswer, removeFromList, signInAnswer, type AddAnswer, type ListField, type ListMemory, type SignInAnswer } from '@/access-answers'
import { isPattern } from '@/patterns'
import { useAdministratorAddress } from '@/setup/setup-address'
import { useBundled } from '@/app-info-state'
import { useDomains } from '@/domains-state'
import { useAdminLoad } from '@/use-admin'
import { useT } from '@/i18n'

/** Who can sign in, as the page offers it: the stored answers, and the organization with people listed beside it. */
type SignInChoice = SignInAnswer | 'organizationListed'

/** Stands in the sentence for the Domains link, so it can be split where it goes. */
const DOMAINS_MARK = '\u0000'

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
  const [drafts, setDrafts] = useState<Record<ListField, string>>({ signIn: '', addAccount: '' })
  const [problems, setProblems] = useState<Record<ListField, EntryProblem>>({ signIn: null, addAccount: null })
  // The address added so the administrator stays signed in, said once under the question.
  const [kept, setKept] = useState<string | null>(null)
  // What each list held before an answer flipped it, so flipping back brings it back.
  const [memory, setMemory] = useState<ListMemory>({})
  // "Your organization and people you list" chosen, even before anyone is on the list.
  const [withListed, setWithListed] = useState(false)
  // The people listed beside the organization, kept when the answer goes back to the organization alone.
  const [listedAside, setListedAside] = useState<string[]>([])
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

  let reason: string | undefined
  if (drafts.signIn.trim() !== '' || drafts.addAccount.trim() !== '') reason = t('admin.access.entryPending')
  else if (lockedMatch !== null) reason = t('admin.settings.locksYouOut')

  const signIn = signInAnswer(rules)
  // The organization with people listed beside it is its own answer, though stored the same way.
  const shown: SignInChoice | null = signIn === 'organization' && (withListed || listOf(rules, 'signIn').length > 0) ? 'organizationListed' : signIn
  const adds = addAnswer(rules)
  const rest = rules.find((rule) => rule.match === '*')

  function change(next: (previous: AccessRule[]) => AccessRule[]) {
    setRules(next)
    if (serverMatch !== null) clearError()
  }

  function answerSignIn(choice: SignInChoice) {
    const answer: SignInAnswer = choice === 'organizationListed' ? 'organization' : choice
    let base = rules
    // The organization alone takes the people listed beside it off, kept to bring back.
    if (choice === 'organization' && shown === 'organizationListed') {
      const taken = listOf(rules, 'signIn').map((rule) => rule.match)
      setListedAside(taken)
      base = taken.reduce((next, match) => removeFromList(next, 'signIn', match), rules)
    }
    const answered = reanswer(base, applySignIn(base, answer), 'signIn', memory)
    let next = answered.rules
    if (choice === 'organizationListed' && listOf(next, 'signIn').length === 0) {
      for (const match of listedAside) next = addToList(next, 'signIn', match)
    }
    setWithListed(choice === 'organizationListed')
    setMemory(answered.memory)
    setKept(null)
    // Rather than refuse the administrator, list them; the answer is still the answer.
    if (canCheck) {
      const after = decide(next, address, 'signIn', ownDomains)
      if (after !== null && !after.allowed && isBuiltIn(next[after.index]?.match ?? '')) {
        next = addToList(next, 'signIn', address.toLowerCase())
        setKept(address)
      }
    }
    change(() => next)
  }

  /** Puts what's typed on a question's list; anything refused stays to be fixed. */
  function add(on: ListField) {
    const typed = drafts[on].trim()
    const setProblem = (problem: EntryProblem) => setProblems((previous) => ({ ...previous, [on]: problem }))
    if (typed === '') {
      setProblem(null)
      return
    }
    const match = typedMatch(typed)
    if (serviceOfMatch(match) === null && !isPattern(match)) {
      setProblem('invalid')
      return
    }
    if (listOf(rules, on).some((rule) => rule.match === match)) {
      setProblem('duplicate')
      return
    }
    if (ownDomains.includes(match)) {
      setProblem('own')
      return
    }
    change((previous) => addToList(previous, on, match))
    setDrafts((previous) => ({ ...previous, [on]: '' }))
    setProblem(null)
  }

  const message = (on: ListField) => {
    const problem = problems[on]
    if (problem === null) return null
    return t(problem === 'invalid' ? 'admin.access.invalidEntry' : problem === 'own' ? 'admin.access.ownAlready' : 'admin.access.duplicate')
  }

  const entries = (on: ListField): ListEntry[] =>
    listOf(rules, on).map((rule) => {
      const service = serviceOfMatch(rule.match)
      return {
        key: rule.match,
        label: service === null ? rule.match : SERVICE_NAME[service],
        name: service === null ? <EntryName match={rule.match} /> : SERVICE_NAME[service],
        detail: service !== null ? <ServiceDetail service={service} /> : ownDomains.includes(rule.match) ? t('admin.access.ownAlready') : undefined,
        problem: on === 'signIn' && locked === rule.match ? t('admin.access.locksYouOut', { address: address ?? '' }) : undefined,
      }
    })

  /** A list as it shows: under its own option (no add label), or as the answer itself (with one). */
  const list = (on: ListField, listTitle: string, addLabel?: string) => (
    <EntryList
      title={listTitle}
      titleHidden={addLabel === undefined}
      entries={entries(on)}
      disabled={busy}
      onRemove={(match) => change((previous) => removeFromList(previous, on, match))}
      field={
        <EntryField
          label={t('admin.access.addTo', { list: listTitle })}
          placeholder={t('admin.access.entryPlaceholder')}
          addLabel={entries(on).length === 0 ? addLabel : undefined}
          startOpen={addLabel === undefined && entries(on).length === 0}
          value={drafts[on]}
          problem={message(on)}
          disabled={busy}
          onChange={(value) => {
            setDrafts((previous) => ({ ...previous, [on]: value }))
            setProblems((previous) => ({ ...previous, [on]: null }))
          }}
          onAdd={() => add(on)}
        />
      }
    />
  )

  /**
   * A question's allowlist, as an option to tick; or, under an answer letting everyone in, what an older rule refuses
   * for this question alone, shown only while it holds something: new refusals go on the Blocklist.
   */
  const option = (on: ListField, blocks: boolean) => {
    if (blocks && entries(on).length === 0) return null
    const name = t(blocks ? 'admin.access.list.refused' : 'admin.access.list.allowlist')
    return (
      <ListOption
        key={`${on}-${blocks}`}
        name={name}
        detail={t(blocks ? 'admin.access.list.refusedDetail' : 'admin.access.list.allowlistDetail')}
        count={entries(on).length}
        disabled={busy}
        onClear={() => {
          const taken = listOf(rules, on).map((rule) => rule.match)
          change((previous) => taken.reduce((next, match) => removeFromList(next, on, match), previous))
          setDrafts((previous) => ({ ...previous, [on]: '' }))
          setProblems((previous) => ({ ...previous, [on]: null }))
          return taken
        }}
        onRestore={(taken) => change((previous) => taken.reduce((next, match) => addToList(next, on, match), previous))}
      >
        {list(on, name)}
      </ListOption>
    )
  }
  // The people listed, under whichever answer lists them; with the administrator's own address said once if it was added.
  const peopleListed = (
    <>
      {kept !== null && (
        <p role="status" className="text-[0.8rem] text-muted-foreground">
          {t('admin.access.keptYou', { address: kept })}
        </p>
      )}
      {list('signIn', t('admin.access.list.people'), t('admin.access.list.addOne'))}
    </>
  )
  const noOrganization = bundled === false ? t('admin.access.noOwnDomains') : undefined
  const builtInLocked = locked !== null && isBuiltIn(locked)
  // Microsoft accounts can't connect at all until its sign-in is set up; until the providers are known, nothing is said.
  const microsoft = providers.data?.find((item) => item.provider === 'microsoft')
  const microsoftBlocked = providers.data !== null && microsoft?.configured !== true && adds !== 'nothing'

  return (
    <form
      noValidate
      onSubmit={(event) => {
        event.preventDefault()
        // An address or domain an answer has made say the same as Everything else changes nothing: it goes.
        const kept = rules.filter((rule) => isBuiltIn(rule.match) || rest === undefined || rule.signIn !== rest.signIn || rule.addAccount !== rest.addAccount)
        if (dirty && reason === undefined) void save({ rules: kept, domains: setting.value.domains ?? [], blocklist: setting.value.blocklist ?? [] })
      }}
    >
      <LeaveGuard dirty={dirty && !busy} />
      <SettingCard id={id} anchor="access" title={title} error={serverMatch === null ? error : null} footer={<SaveButton busy={busy} dirty={dirty} reason={reason} />} bare>
        <p className="max-w-prose text-sm text-muted-foreground">
          {/* The sentence in its language, Domains linked where it puts it. */}
          {t('admin.access.defaults', { domains: DOMAINS_MARK })
            .split(DOMAINS_MARK)
            .map((part, at) => (
              <Fragment key={at}>
                {at > 0 && (
                  <Link to="/domains" className="text-foreground underline underline-offset-4">
                    {t('admin.section.domains')}
                  </Link>
                )}
                {part}
              </Fragment>
            ))}
        </p>

        <AnswerGroup<SignInChoice>
          question={t('admin.access.signInQuestion')}
          value={shown}
          disabled={busy}
          options={[
            { value: 'organization', label: t('admin.access.answer.organization'), detail: t('admin.access.answer.organizationDetail'), unavailable: noOrganization },
            {
              value: 'anyone',
              label: t('admin.access.answer.anyone'),
              detail: t('admin.access.answer.anyoneDetail'),
              content: (
                <>
                  <Notice tone="warning">{t('admin.access.anyoneWarning')}</Notice>
                  {option('signIn', true)}
                </>
              ),
            },
            { value: 'listed', label: t('admin.access.answer.listed'), detail: t('admin.access.answer.listedDetail'), content: peopleListed },
            {
              value: 'organizationListed',
              label: t('admin.access.answer.organizationListed'),
              detail: t('admin.access.answer.organizationListedDetail'),
              unavailable: noOrganization,
              content: peopleListed,
            },
          ]}
          onChoose={answerSignIn}
        >
          {builtInLocked && <p className="text-sm text-destructive">{t('admin.access.locksYouOut', { address: address ?? '' })}</p>}
          {/* Rules no answer describes: their list, under the answers. */}
          {shown === null && option('signIn', rest?.signIn === true)}
        </AnswerGroup>

        <AnswerGroup<AddAnswer>
          question={t('admin.access.addQuestion')}
          value={adds}
          disabled={busy}
          options={[
            { value: 'any', label: t('admin.access.answer.any'), detail: t('admin.access.answer.anyDetail'), content: option('addAccount', true) },
            { value: 'organization', label: t('admin.access.answer.ownOnly'), unavailable: noOrganization, content: option('addAccount', false) },
            { value: 'nothing', label: t('admin.access.answer.nothing'), detail: t('admin.access.answer.nothingDetail'), content: option('addAccount', false) },
          ]}
          onChoose={(answer) => {
            const answered = reanswer(rules, applyAdd(rules, answer), 'addAccount', memory)
            setMemory(answered.memory)
            change(() => answered.rules)
          }}
        >
          {microsoftBlocked && (
            <p className="max-w-prose text-[0.8rem] text-muted-foreground">
              {t('admin.access.microsoftNotSetUp')}{' '}
              <Link to="/sign-in-providers#microsoft" className="text-foreground underline underline-offset-4">
                {t('admin.access.setUpNow')}
              </Link>
            </p>
          )}
          {adds === null && option('addAccount', rest?.addAccount === true)}
        </AnswerGroup>
      </SettingCard>
    </form>
  )
}
