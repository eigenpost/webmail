/**
 * Who may use this webmail, as two plain questions: who can sign in, and what accounts can be added. Each answer
 * sets your organization's row and Everything else (see access-answers); under each question one list names what
 * differs from its answer. Who signs in offers an Allowlist answer, with your organization alongside it as an option
 * to tick. The add question's narrower answers offer an allowlist to tick. Blocking is the Blocklist page's. An
 * address, a domain, or a service by name goes on a list; a service also covers the domains it hosts. These are the
 * defaults: a domain's own page can change what can be added and where to sign in, and the page says so.
 *
 * Answering so the signed-in administrator would be refused adds their address to the sign-in list instead, and
 * says so; a list entry that would refuse them says it and holds Save. Whether Microsoft accounts can connect at all
 * is the sign-in providers' business: the add question says so while Microsoft sign-in isn't set up. One Save
 * stores the rules, and the domains' own lists go back unchanged.
 */
import { Fragment, useId, useState } from 'react'
import { Link } from 'react-router'
import { listProviders } from '@eigenpost/api'
import type { AccessRule, AccessSetting, Setting } from '@eigenpost/api/types'
import { Notice } from '@eigenpost/ui/components/notice'
import { SaveButton, SettingCard } from '@/sections/settings-card'
import { same, useSettingSave } from '@/sections/settings-save'
import { AnswerGroup, EntryField, EntryList, LeaveGuard, ListOption } from '@/sections/access-rows'
import { matchEntry, noneFor } from '@/access-entries'
import { decide, entryChoices, isBuiltIn } from '@/access-rules'
import { addAnswer, addToList, applyAdd, applySignIn, listOf, reanswer, removeFromList, signInAnswer, type AddAnswer, type ListField, type ListMemory, type SignInAnswer } from '@/access-answers'
import { useAdministratorAddress } from '@/setup/setup-address'
import { useBundled } from '@/app-info-state'
import { useDomains } from '@/domains-state'
import { useAdminLoad } from '@/use-admin'
import { useT } from '@/i18n'

/** Who can sign in, as stored and kept: the stored answers, and the Allowlist with your organization ticked too. */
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
  // The address added so the administrator stays signed in, said once under the question.
  const [kept, setKept] = useState<string | null>(null)
  // What each list held before an answer flipped it, so flipping back brings it back.
  const [memory, setMemory] = useState<ListMemory>({})
  // The Allowlist with your organization too, even before anything is on the list.
  const [withListed, setWithListed] = useState(false)
  // The allowlist beside the organization, kept when the answer goes back to the organization alone.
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
  // The organization with an allowlist beside it is the Allowlist answer with the organization ticked, though stored as the organization.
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
    // The organization alone takes the allowlist beside it off, kept to bring back.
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

  const entries = (on: ListField) =>
    listOf(rules, on).map((rule) => ({
      ...matchEntry(rule.match, t, ownDomains.includes(rule.match) ? t('admin.access.ownAlready') : undefined),
      problem: on === 'signIn' && locked === rule.match ? t('admin.access.locksYouOut', { address: address ?? '' }) : undefined,
    }))

  /** A question's list, under the answer or option that names it. */
  const list = (on: ListField, listTitle: string) => {
    const listed = listOf(rules, on).map((rule) => rule.match)
    return (
      <EntryList
        title={listTitle}
        level="h4"
        entries={entries(on)}
        empty={t('admin.access.list.empty')}
        disabled={busy}
        onRemove={(match) => change((previous) => removeFromList(previous, on, match))}
        field={
          <EntryField
            label={t('admin.access.addTo', { list: listTitle })}
            placeholder={t('admin.access.entryPlaceholder')}
            value={drafts[on]}
            choices={entryChoices(drafts[on], listed)
              .filter((match) => !ownDomains.includes(match))
              .map((match) => matchEntry(match, t))}
            none={noneFor(drafts[on], listed, ownDomains, t)}
            disabled={busy}
            onChange={(value) => setDrafts((previous) => ({ ...previous, [on]: value }))}
            onPick={(match) => change((previous) => addToList(previous, on, match))}
          />
        }
      />
    )
  }

  /** A question's allowlist, under an answer that lets only some in, as an option to tick. Blocking is the Blocklist's. */
  const option = (on: ListField) => {
    const name = t('admin.access.list.allowlist')
    return (
      <ListOption
        key={on}
        name={name}
        detail={t('admin.access.list.allowlistDetail')}
        count={entries(on).length}
        disabled={busy}
        onClear={() => {
          const taken = listOf(rules, on).map((rule) => rule.match)
          change((previous) => taken.reduce((next, match) => removeFromList(next, on, match), previous))
          setDrafts((previous) => ({ ...previous, [on]: '' }))
          return taken
        }}
        onRestore={(taken) => change((previous) => taken.reduce((next, match) => addToList(next, on, match), previous))}
      >
        {list(on, name)}
      </ListOption>
    )
  }
  const noOrganization = bundled === false ? t('admin.access.noOwnDomains') : undefined
  const builtInLocked = locked !== null && isBuiltIn(locked)
  // The Allowlist answer: your organization ticked in or not, the administrator's own address said once if it was added, and the list.
  const allowlist = (
    <div className="flex flex-col gap-3">
      <label className={`flex items-center gap-3 text-sm ${busy || noOrganization !== undefined ? 'cursor-not-allowed opacity-60' : 'cursor-pointer'}`}>
        <input
          type="checkbox"
          checked={shown === 'organizationListed'}
          disabled={busy || noOrganization !== undefined}
          aria-describedby={noOrganization === undefined ? undefined : `${id}-no-organization`}
          className="size-4 shrink-0 accent-primary pointer-coarse:size-5"
          onChange={(event) => answerSignIn(event.target.checked ? 'organizationListed' : 'listed')}
        />
        <span className="font-medium">{t('admin.access.answer.organizationToo')}</span>
      </label>
      {noOrganization !== undefined && (
        <p id={`${id}-no-organization`} className="-mt-2 ps-7 text-[0.8rem] text-muted-foreground">
          {noOrganization}
        </p>
      )}
      {kept !== null && (
        <p role="status" className="text-[0.8rem] text-muted-foreground">
          {t('admin.access.keptYou', { address: kept })}
        </p>
      )}
      {list('signIn', t('admin.access.answer.listed'))}
    </div>
  )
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

        <AnswerGroup<SignInChoice>
          question={t('admin.access.signInQuestion')}
          value={shown === 'organizationListed' ? 'listed' : shown}
          disabled={busy}
          options={[
            { value: 'organization', label: t('admin.access.answer.organization'), detail: t('admin.access.answer.organizationDetail'), unavailable: noOrganization },
            {
              value: 'anyone',
              label: t('admin.access.answer.anyone'),
              detail: t('admin.access.answer.anyoneDetail'),
              content: <Notice tone="warning">{t('admin.access.anyoneWarning')}</Notice>,
            },
            { value: 'listed', label: t('admin.access.answer.listed'), detail: t('admin.access.answer.listedDetail'), content: allowlist },
          ]}
          onChoose={answerSignIn}
        >
          {builtInLocked && <p className="text-sm text-destructive">{t('admin.access.locksYouOut', { address: address ?? '' })}</p>}
          {/* Rules no answer describes: their list, under the answers. */}
          {shown === null && rest?.signIn !== true && option('signIn')}
        </AnswerGroup>

        <AnswerGroup<AddAnswer>
          question={t('admin.access.addQuestion')}
          value={adds}
          disabled={busy}
          options={[
            { value: 'any', label: t('admin.access.answer.any'), detail: t('admin.access.answer.anyDetail') },
            { value: 'organization', label: t('admin.access.answer.ownOnly'), unavailable: noOrganization, content: option('addAccount') },
            { value: 'nothing', label: t('admin.access.answer.nothing'), detail: t('admin.access.answer.nothingDetail'), content: option('addAccount') },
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
              <Link to="/settings/sign-in-providers#microsoft" className="text-foreground underline underline-offset-4">
                {t('admin.access.setUpNow')}
              </Link>
            </p>
          )}
          {adds === null && rest?.addAccount !== true && option('addAccount')}
        </AnswerGroup>
      </SettingCard>
    </form>
  )
}

/** What the Access page decides, Domains linked where the sentence puts it. */
export function AccessLead() {
  const t = useT()
  return (
    <>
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
    </>
  )
}
