/**
 * The pieces the Access page and a domain's Access page share, so the two read as one tool: a question and its answers,
 * a question's list, what a service on it covers, the field adding to it, and the leave guard both pages ask
 * before unsaved changes go.
 */
import { Fragment, createContext, useContext, useId, useState, type ReactNode } from 'react'
import { useNavigate } from 'react-router'
import { XIcon, type LucideIcon } from 'lucide-react'
import type { ExternalService } from '@imapio/api/types'
import { Button } from '@imapio/ui/components/button'
import { cn } from '@imapio/ui/lib/utils'
import { Combobox, ComboboxContent, ComboboxEmpty, ComboboxInput, ComboboxItem, ComboboxList } from '@imapio/ui/components/combobox'
import { ConfirmDialog } from '@/sections/admin-shared'
import { SERVICE_ADDRESSES, SERVICE_NAME, isSignInProvider } from '@/access-rules'
import { useLeaveGuard } from '@/use-leave-guard'
import { useT } from '@/i18n'
import { FRAME } from '@/frame'

/** The heading of the question a list sits under, so two lists with the same title are told apart. */
const QuestionHeading = createContext<string | undefined>(undefined)

/**
 * One plain question and its answers, one line each with what it means under it. An answer that can't be chosen
 * says why in its place. Nothing chosen (`null`) leaves every answer unchecked; the page says what decides instead.
 * What an answer needs, its list or a warning, shows under it while it's chosen; anything else comes after the answers.
 */
export function AnswerGroup<A extends string>({
  question,
  hint,
  value,
  options,
  disabled,
  onChoose,
  children,
}: {
  question: string
  hint?: ReactNode
  value: A | null
  /** `content` shows under its answer while that answer is chosen: its list, or a warning it needs. */
  options: ReadonlyArray<{ value: A; label: string; detail?: string; unavailable?: string; content?: ReactNode }>
  disabled: boolean
  onChoose: (answer: A) => void
  children?: ReactNode
}) {
  const id = useId()
  return (
    <fieldset className="flex min-w-0 flex-col gap-3">
      <legend className="contents">
        {/* A heading too, so both pages' questions are found and announced alike. */}
        <h2 id={`${id}-question`} className="text-base font-semibold">
          {question}
        </h2>
      </legend>
      {hint !== undefined && <div className="-mt-2 text-[0.8rem] text-muted-foreground">{hint}</div>}
      <div className="flex flex-col">
        {options.map((option) => {
          const detail = option.unavailable ?? option.detail
          const off = disabled || option.unavailable !== undefined
          return (
            <Fragment key={option.value}>
            <label className={`flex items-start gap-3 py-2 ${off ? 'cursor-not-allowed opacity-60' : 'cursor-pointer'}`}>
              <input
                type="radio"
                name={id}
                value={option.value}
                checked={value === option.value}
                disabled={off}
                aria-labelledby={`${id}-${option.value}-label`}
                aria-describedby={detail === undefined ? undefined : `${id}-${option.value}`}
                className="mt-0.5 size-4 shrink-0 accent-primary pointer-coarse:size-5"
                onChange={() => onChoose(option.value)}
              />
              <span className="flex min-w-0 flex-col gap-0.5 text-sm">
                <span id={`${id}-${option.value}-label`} className="font-medium">
                  {option.label}
                </span>
                {detail !== undefined && (
                  <span id={`${id}-${option.value}`} className="text-[0.8rem] text-muted-foreground">
                    {detail}
                  </span>
                )}
              </span>
            </label>
            {value === option.value && option.content !== undefined && (
              <div className="flex flex-col gap-3 pb-2 ps-7">
                <QuestionHeading value={`${id}-question`}>{option.content}</QuestionHeading>
              </div>
            )}
            </Fragment>
          )
        })}
      </div>
      <QuestionHeading value={`${id}-question`}>{children}</QuestionHeading>
    </fieldset>
  )
}

/** One entry on a list: a mark for its kind, its name, what it covers, and its Remove (or what stands in for it); under it, why it can't stay, if so. */
export interface ListEntry {
  key: string
  name: ReactNode
  /** The entry in words, for its Remove's label. */
  label: string
  detail?: ReactNode
  problem?: string
  icon?: LucideIcon
  /** In place of Remove, for an entry that always stays. */
  fixed?: ReactNode
}

/** An entry's mark, name and detail, on the list and among the field's choices alike. */
function EntryLook({ entry }: { entry: ListEntry }) {
  const Icon = entry.icon
  return (
    <>
      {Icon !== undefined && (
        <span aria-hidden className="grid size-8 shrink-0 place-items-center rounded-md bg-muted text-muted-foreground">
          <Icon className="size-4" />
        </span>
      )}
      <span className="flex min-w-0 flex-1 flex-col text-sm">
        <span className="min-w-0 font-medium break-words">{entry.name}</span>
        {entry.detail !== undefined && <span className="text-[0.8rem] break-words text-muted-foreground">{entry.detail}</span>}
      </span>
    </>
  )
}

/**
 * A list as one framed panel: the field adding to it on top, always open, then what's on it, or one quiet line when
 * nothing is. Every list on the access pages is one of these. Its title is for screen readers; the answer, option or
 * heading above it already names it, and it is named with its question too, as both questions can have an Allowlist.
 */
export function EntryList({
  title,
  labelledBy,
  level = 'h3',
  entries,
  empty,
  disabled,
  onRemove,
  field,
}: {
  title: string
  /** A visible heading that names the list instead of its own hidden one. */
  labelledBy?: string
  level?: 'h2' | 'h3' | 'h4'
  entries: readonly ListEntry[]
  /** What an empty list says. */
  empty?: string
  disabled: boolean
  onRemove: (key: string) => void
  /** The field adding to the list; left out when something else adds to it, as a dialog. */
  field?: ReactNode
}) {
  const t = useT()
  const id = useId()
  const question = useContext(QuestionHeading)
  const Heading = level
  return (
    <section
      aria-labelledby={labelledBy ?? (question === undefined ? id : `${question} ${id}`)}
      className={FRAME}
    >
      {labelledBy === undefined && (
        <Heading id={id} className="sr-only">
          {title}
        </Heading>
      )}
      {field !== undefined && <div className="p-3">{field}</div>}
      {entries.length === 0 ? (
        empty !== undefined && <p className={cn('px-3 py-2.5 text-sm text-muted-foreground', field !== undefined && 'border-t')}>{empty}</p>
      ) : (
        <ul className={cn('flex flex-col divide-y', field !== undefined && 'border-t')}>
          {entries.map((entry) => (
            <li key={entry.key} className="flex flex-col gap-1 px-3 py-2.5">
              <div className="flex items-center gap-3">
                <EntryLook entry={entry} />
                {entry.fixed ?? (
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-sm"
                    className="shrink-0 text-muted-foreground hover:text-foreground pointer-coarse:size-11"
                    disabled={disabled}
                    aria-label={t('admin.patterns.remove', { value: entry.label })}
                    onClick={() => onRemove(entry.key)}
                  >
                    <XIcon />
                  </Button>
                )}
              </div>
              {entry.problem !== undefined && <p className={`text-sm text-destructive ${entry.icon === undefined ? '' : 'ps-11'}`}>{entry.problem}</p>}
            </li>
          ))}
        </ul>
      )}
    </section>
  )
}

/** An address or domain entry's name, as typed: an address reads left to right in every language. */
export function EntryName({ match }: { match: string }) {
  return (
    <span dir="ltr" className="break-all">
      {match}
    </span>
  )
}

/**
 * A named list picked from what this install knows, as the same panel: typing offers the known names that contain it,
 * and with `accepts`, the typed name itself. The name shows as its own heading, for lists outside a question.
 */
export function PickList({
  label,
  level = 'h3',
  values,
  choices,
  accepts,
  icon,
  placeholder,
  error,
  disabled,
  onChange,
}: {
  label: string
  level?: 'h2' | 'h3'
  values: readonly string[]
  choices: readonly string[]
  accepts?: (typed: string) => boolean
  icon: LucideIcon
  placeholder: string
  error: string | null
  disabled: boolean
  onChange: (values: string[]) => void
}) {
  const t = useT()
  const id = useId()
  const [draft, setDraft] = useState('')
  const typed = draft.trim().toLowerCase()
  const known = choices.filter((value) => !values.includes(value) && (typed === '' || value.toLowerCase().includes(typed)))
  const offered = accepts !== undefined && typed !== '' && accepts(typed) && !choices.includes(typed) && !values.includes(typed) ? [typed] : []
  const entry = (value: string): ListEntry => ({ key: value, label: value, name: <EntryName match={value} />, icon })
  const Heading = level
  return (
    <div className="flex flex-col gap-2">
      <Heading id={`${id}-title`} className="text-sm font-medium">
        {label}
      </Heading>
      <EntryList
        title={label}
        labelledBy={`${id}-title`}
        entries={values.map(entry)}
        empty={t('admin.access.list.empty')}
        disabled={disabled}
        onRemove={(value) => onChange(values.filter((item) => item !== value))}
        field={
          <EntryField
            label={t('admin.list.addTo', { list: label })}
            placeholder={placeholder}
            value={draft}
            choices={[...offered, ...known].map(entry)}
            none={t(typed !== '' && values.includes(typed) ? 'admin.access.duplicate' : 'admin.noMatch')}
            disabled={disabled}
            describedBy={error === null ? undefined : `${id}-error`}
            onChange={setDraft}
            onPick={(value) => onChange([...values, value])}
          />
        }
      />
      {error !== null && (
        <p id={`${id}-error`} role="alert" className="text-sm text-destructive">
          {error}
        </p>
      )}
    </div>
  )
}

/** What a service row covers. */
export function ServiceDetail({ service, children }: { service: ExternalService; children?: ReactNode }) {
  const t = useT()
  return (
    <>
      <span dir="ltr">{SERVICE_ADDRESSES[service]}</span>
      {isSignInProvider(service) && <> {t('admin.external.hosted', { provider: SERVICE_NAME[service] })}</>}
      {children}
    </>
  )
}

/**
 * Adding to a list: typing offers what it could add, each as the list would show it, and picking one (Enter takes the
 * first) adds it and empties the field. With nothing to offer, the open list says why (`none`). A page holds Save
 * while anything typed is neither added nor cleared, so nothing typed is lost or added unseen.
 */
export function EntryField({
  label,
  placeholder,
  value,
  choices,
  none,
  disabled,
  describedBy,
  onChange,
  onPick,
}: {
  /** The field's name in words, saying which list it adds to. */
  label: string
  /** What may be typed, in plain words. */
  placeholder: string
  value: string
  /** What's typed could be added as these. */
  choices: readonly ListEntry[]
  /** Why nothing is offered for what's typed. */
  none: string
  disabled: boolean
  describedBy?: string
  onChange: (value: string) => void
  onPick: (key: string) => void
}) {
  const byKey = new Map(choices.map((choice) => [choice.key, choice]))
  return (
    <Combobox
      items={choices.map((choice) => choice.key)}
      filter={null}
      autoHighlight
      value={null}
      disabled={disabled}
      inputValue={value}
      onInputValueChange={(next: string, details: { reason: string }) => {
        // Picking an entry adds it and empties the field; the entry's own text never fills it.
        if (details.reason !== 'item-press') onChange(next)
      }}
      onValueChange={(key: string | null) => {
        if (key === null) return
        onPick(key)
        onChange('')
      }}
    >
      <ComboboxInput
        showTrigger={false}
        className="w-full"
        autoComplete="off"
        autoCapitalize="none"
        spellCheck={false}
        placeholder={placeholder}
        aria-label={label}
        aria-describedby={describedBy}
      />
      <ComboboxContent>
        <ComboboxEmpty>{none}</ComboboxEmpty>
        <ComboboxList>
          {(key: string) => {
            const choice = byKey.get(key)
            return (
              <ComboboxItem key={key} value={key} className="gap-3 py-1.5">
                {choice !== undefined && <EntryLook entry={choice} />}
              </ComboboxItem>
            )
          }}
        </ComboboxList>
      </ComboboxContent>
    </Combobox>
  )
}


/**
 * An allowlist or blocklist under a question's answers, as an option to tick: its name and what it does, and the list
 * once ticked. A list with entries shows ticked. Unticking takes the entries off; ticking again in this visit brings
 * them back. The caller keys it by which list it is, so a list that flips with the answer starts afresh.
 */
export function ListOption({
  name,
  detail,
  count,
  disabled,
  onClear,
  onRestore,
  children,
}: {
  name: string
  detail: string
  /** How many entries the list has now. */
  count: number
  disabled: boolean
  /** Takes every entry off and gives back what was taken. */
  onClear: () => string[]
  onRestore: (entries: readonly string[]) => void
  children: ReactNode
}) {
  const id = useId()
  const question = useContext(QuestionHeading)
  const [ticked, setTicked] = useState(false)
  const [stash, setStash] = useState<string[]>([])
  const checked = ticked || count > 0
  return (
    <div className="flex flex-col gap-2">
      <label className={`flex items-start gap-3 py-2 ${disabled ? 'cursor-not-allowed opacity-60' : 'cursor-pointer'}`}>
        <input
          type="checkbox"
          checked={checked}
          disabled={disabled}
          aria-labelledby={question === undefined ? `${id}-name` : `${question} ${id}-name`}
          aria-describedby={`${id}-detail`}
          className="mt-0.5 size-4 shrink-0 accent-primary pointer-coarse:size-5"
          onChange={(event) => {
            if (event.target.checked) {
              setTicked(true)
              if (stash.length > 0) onRestore(stash)
              return
            }
            setStash(onClear())
            setTicked(false)
          }}
        />
        <span className="flex min-w-0 flex-col gap-0.5 text-sm">
          <span id={`${id}-name`} className="font-medium">
            {name}
          </span>
          <span id={`${id}-detail`} className="text-[0.8rem] text-muted-foreground">
            {detail}
          </span>
        </span>
      </label>
      {checked && <div className="ps-7">{children}</div>}
    </div>
  )
}

/** Leaving with unsaved changes asks first; the dialog it shows. */
export function LeaveGuard({ dirty }: { dirty: boolean }) {
  const t = useT()
  const navigate = useNavigate()
  const [leaveTo, setLeaveTo] = useState<string | null>(null)
  useLeaveGuard(dirty, setLeaveTo)
  return (
    <ConfirmDialog
      open={leaveTo !== null}
      title={t('admin.brands.discardTitle')}
      confirm={t('admin.brands.discard')}
      failed="admin.settings.saveFailed"
      onConfirm={async () => {
        const to = leaveTo
        setLeaveTo(null)
        if (to !== null) await navigate(to)
      }}
      onClose={() => setLeaveTo(null)}
    />
  )
}
