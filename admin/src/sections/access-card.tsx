/**
 * Who may use this webmail: one row for this install's own domains, one per outside service, one per address or
 * domain added, then everything else, each signing in and adding, adding only, or off. The most specific row
 * covering an address decides, so what a row says is what happens. One Save stores every row.
 *
 * A preset sets every outside service at once. Google's and Microsoft's rows also hold their sign-in page's
 * set-up, which saves on its own. A change that would refuse the signed-in administrator names the row that
 * would, and can't be saved.
 */
import { useId, useState, type KeyboardEvent, type ReactNode } from 'react'
import { XIcon } from 'lucide-react'
import { listProviders } from '@imapio/api'
import type { AccessRule, AccessSetting, ExternalService, Setting } from '@imapio/api/types'
import { Button } from '@imapio/ui/components/button'
import { Input } from '@imapio/ui/components/input'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@imapio/ui/components/select'
import { UnavailableIf } from '@imapio/ui/components/unavailable'
import { AdminLoadError, Segmented } from '@/sections/admin-shared'
import { SaveButton, SettingCard } from '@/sections/settings-card'
import { same, useSettingSave } from '@/sections/settings-save'
import { ProviderCard, ProviderUnavailable } from '@/sections/outside-accounts'
import { EXTERNAL_SERVICES, SERVICE_ADDRESSES, SERVICE_NAME, decide, isSignInProvider } from '@/access-rules'
import { isPattern } from '@/patterns'
import { useAdministratorAddress } from '@/setup/setup-address'
import { useBundled } from '@/app-info-state'
import { useDomains } from '@/domains-state'
import { useAdminLoad } from '@/use-admin'
import { useT, type TranslationKey } from '@/i18n'

type Choice = 'both' | 'add' | 'off' | 'signIn'

const RULE_OF: Record<Choice, { signIn: boolean; addAccount: boolean }> = {
  both: { signIn: true, addAccount: true },
  add: { signIn: false, addAccount: true },
  off: { signIn: false, addAccount: false },
  signIn: { signIn: true, addAccount: false },
}

const CHOICE_LABEL: Record<Choice, TranslationKey> = {
  both: 'admin.external.status.both',
  add: 'admin.external.status.add',
  off: 'admin.external.off',
  signIn: 'admin.external.status.signIn',
}

function choiceOf(rule: { signIn: boolean; addAccount: boolean }): Choice {
  if (rule.signIn) return rule.addAccount ? 'both' : 'signIn'
  return rule.addAccount ? 'add' : 'off'
}

function isChoice(value: unknown): value is Choice {
  return value === 'both' || value === 'add' || value === 'off' || value === 'signIn'
}

type Preset = 'both' | 'add' | 'off'
const PRESETS: readonly Preset[] = ['both', 'add', 'off']
const PRESET_LABEL: Record<Preset, TranslationKey> = {
  both: 'admin.external.preset.both',
  add: 'admin.external.preset.add',
  off: 'admin.external.preset.off',
}

const serviceMatch = (service: ExternalService) => `service:${service}`
const isBuiltIn = (match: string) => match === 'own' || match === '*' || match.startsWith('service:')

/** What an entry looks like. */
const PLAIN_EXAMPLE = 'example.com, *.example.org, alice@example.net'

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
  const [problem, setProblem] = useState<'invalid' | 'duplicate' | null>(null)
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
  if (problem === 'invalid') reason = t('admin.patterns.fixEntry')
  else if (lockedMatch !== null) reason = t('admin.settings.locksYouOut')

  function change(next: (previous: AccessRule[]) => AccessRule[]) {
    setRules(next)
    if (serverMatch !== null) clearError()
  }

  function choose(match: string, choice: Choice) {
    change((previous) => previous.map((rule) => (rule.match === match ? { ...rule, ...RULE_OF[choice] } : rule)))
  }

  function preset(choice: Preset) {
    change((previous) => previous.map((rule) => (rule.match.startsWith('service:') ? { ...rule, ...RULE_OF[choice] } : rule)))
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
    change((previous) => {
      const rest = previous.findIndex((rule) => rule.match === '*')
      const at = rest === -1 ? previous.length : rest
      return [...previous.slice(0, at), { match: entry, ...RULE_OF.both }, ...previous.slice(at)]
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

  const storedChoice = (match: string) => {
    const rule = stored.find((item) => item.match === match)
    return rule === undefined ? null : choiceOf(rule)
  }
  const own = rules.find((rule) => rule.match === 'own')
  const rest = rules.find((rule) => rule.match === '*')
  const patterns = rules.filter((rule) => !isBuiltIn(rule.match))
  const services = EXTERNAL_SERVICES.flatMap((service) => {
    const rule = rules.find((item) => item.match === serviceMatch(service))
    return rule === undefined ? [] : [{ service, rule }]
  })
  const chosenPreset = PRESETS.find((choice) => services.every(({ rule }) => choiceOf(rule) === choice)) ?? null

  const row = (rule: AccessRule, name: ReactNode, props: Omit<RowProps, 'name' | 'choice' | 'storedChoice' | 'onChange' | 'locked' | 'disabled'> = {}) => (
    <AccessRow
      key={rule.match}
      name={name}
      choice={choiceOf(rule)}
      storedChoice={storedChoice(rule.match)}
      onChange={(choice) => choose(rule.match, choice)}
      locked={locked === rule.match}
      disabled={busy}
      {...props}
    />
  )

  const message = problem === null ? null : t(problem === 'invalid' ? 'admin.patterns.invalid' : 'admin.access.duplicate')

  return (
    <form
      noValidate
      onSubmit={(event) => {
        event.preventDefault()
        // The sign-in set-up's form, in its dialog, submits through here too; only this card's Save saves it.
        if (event.target !== event.currentTarget) return
        if (dirty && reason === undefined) void save({ rules })
      }}
    >
      <SettingCard
        id={id}
        anchor="access"
        title={title}
        error={serverMatch === null ? error : null}
        footer={<SaveButton busy={busy} dirty={dirty} reason={reason} />}
      >
        {own !== undefined && (
          <ul className="flex flex-col divide-y rounded-lg border">
            {row(own, t('admin.access.own'), {
              detail: domains !== null && domains.length > 0 ? <span dir="ltr">{domains.map((entry) => entry.domain).join(', ')}</span> : undefined,
            })}
          </ul>
        )}

        <div className="flex flex-col gap-3">
          <h3 id={`${id}-services`} className="text-sm font-semibold">
            {t('admin.access.services')}
          </h3>
          <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
            <Segmented
              labelledBy={`${id}-services`}
              stack
              value={chosenPreset}
              disabled={busy}
              options={PRESETS.map((choice) => ({ value: choice, label: t(PRESET_LABEL[choice]) }))}
              onChange={preset}
            />
            {chosenPreset === null && <span className="text-sm text-muted-foreground">{t('admin.external.preset.custom')}</span>}
          </div>
          {providers.error !== null && <AdminLoadError error={providers.error} fallback="admin.providers.loadFailed" onRetry={providers.reload} />}
          <ul aria-labelledby={`${id}-services`} className="flex flex-col divide-y rounded-lg border">
            {services.map(({ service, rule }) => {
              const name = SERVICE_NAME[service]
              const inUse = choiceOf(rule) !== 'off'
              let setUp: ReactNode = null
              if (isSignInProvider(service) && providers.data !== null) {
                const provider = providers.data.find((item) => item.provider === service)
                setUp =
                  provider === undefined ? (
                    <ProviderUnavailable provider={service} inUse={inUse} />
                  ) : (
                    <ProviderCard settings={provider} reloading={providers.loading} onChanged={providers.reload} inUse={inUse} />
                  )
              }
              return row(rule, name, {
                detail: (
                  <>
                    <span dir="ltr">{SERVICE_ADDRESSES[service]}</span>
                    {isSignInProvider(service) && <> {t('admin.external.hosted', { provider: name })}</>}
                  </>
                ),
                children: setUp,
              })
            })}
          </ul>
        </div>

        <div className="flex flex-col gap-3">
          <h3 id={`${id}-patterns`} className="text-sm font-semibold">
            {t('admin.settings.access.entries')}
          </h3>
          {patterns.length > 0 && (
            <ul aria-labelledby={`${id}-patterns`} className="flex flex-col divide-y rounded-lg border">
              {patterns.map((rule) =>
                row(
                  rule,
                  <span dir="ltr" className="font-mono text-xs break-all">
                    {rule.match}
                  </span>,
                  {
                    action: (
                      <Button
                        type="button"
                        variant="ghost"
                        size="icon-sm"
                        className="shrink-0 text-muted-foreground hover:text-foreground pointer-coarse:size-11"
                        disabled={busy}
                        aria-label={t('admin.patterns.remove', { value: rule.match })}
                        onClick={() => change((previous) => previous.filter((item) => item.match !== rule.match))}
                      >
                        <XIcon />
                      </Button>
                    ),
                  },
                ),
              )}
            </ul>
          )}
          <div className="flex flex-col gap-1.5">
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
          </div>
        </div>

        {rest !== undefined && <ul className="flex flex-col divide-y rounded-lg border">{row(rest, t('admin.access.everythingElse'))}</ul>}
      </SettingCard>
    </form>
  )
}

interface RowProps {
  name: ReactNode
  /** A line under the name: the domains it covers. */
  detail?: ReactNode
  choice: Choice
  /** What is stored for the row, so "Sign in only" stays offered where it was chosen before. */
  storedChoice: Choice | null
  onChange: (choice: Choice) => void
  /** This row would refuse the signed-in administrator. */
  locked: boolean
  disabled: boolean
  /** Beside the choice: Remove. */
  action?: ReactNode
  /** Under the row: a provider's sign-in set-up. */
  children?: ReactNode
}

/** One row: its name and what it covers, its choice beside it (under it when narrow), and anything it holds. */
function AccessRow({ name, detail, choice, storedChoice, onChange, locked, disabled, action, children }: RowProps) {
  const t = useT()
  const id = useId()
  const choices: Choice[] = ['both', 'add', 'off']
  // "Sign in only" is kept for a row set so before, never offered to a new one.
  if (choice === 'signIn' || storedChoice === 'signIn') choices.splice(1, 0, 'signIn')
  const items = choices.map((value) => ({ value, label: t(CHOICE_LABEL[value]) }))
  return (
    <li className="flex flex-col gap-2 px-4 py-3">
      <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
        <div className="flex min-w-0 flex-1 basis-48 flex-col gap-0.5 text-sm">
          <span id={`${id}-name`} className="font-medium break-words">
            {name}
          </span>
          {detail !== undefined && <span className="text-xs break-words text-muted-foreground">{detail}</span>}
        </div>
        <div className="flex items-center gap-1">
          <Select
            value={choice}
            items={items}
            disabled={disabled}
            onValueChange={(value) => {
              if (isChoice(value)) onChange(value)
            }}
          >
            <SelectTrigger
              aria-labelledby={`${id}-name`}
              aria-invalid={locked}
              aria-describedby={locked ? `${id}-locked` : undefined}
              className="w-40"
            >
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {items.map((item) => (
                <SelectItem key={item.value} value={item.value}>
                  {item.label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
          {action}
        </div>
      </div>
      {locked && (
        <p id={`${id}-locked`} className="text-sm text-destructive">
          {t('admin.settings.locksYouOut')}
        </p>
      )}
      {children}
    </li>
  )
}
