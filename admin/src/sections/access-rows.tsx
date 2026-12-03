/**
 * The pieces the Access page and a domain's Access page share, so the two read as one tool: a question and its answers,
 * a question's list, what a service on it covers, the field adding to it, and the leave guard both pages ask
 * before unsaved changes go.
 */
import { Fragment, createContext, useContext, useId, useRef, useState, type KeyboardEvent, type ReactNode } from 'react'
import { useNavigate } from 'react-router'
import { CheckIcon, PlusIcon, XIcon } from 'lucide-react'
import type { ExternalService } from '@imapio/api/types'
import { Button } from '@imapio/ui/components/button'
import { Input } from '@imapio/ui/components/input'
import { UnavailableIf } from '@imapio/ui/components/unavailable'
import { ConfirmDialog } from '@/sections/admin-shared'
import { SERVICE_ADDRESSES, SERVICE_NAME, isSignInProvider } from '@/access-rules'
import { useLeaveGuard } from '@/use-leave-guard'
import { useT } from '@/i18n'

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

/** One entry on a list: its name, what it covers, and its Remove; under it, why it can't stay, if so. */
export interface ListEntry {
  key: string
  name: ReactNode
  /** The entry in words, for its Remove's label. */
  label: string
  detail?: ReactNode
  problem?: string
}

/**
 * A question's one list: the addresses, domains and services it names, then the field adding one. Its title says
 * what being on it means ("Allowlist", "Blocklist", "People you list"). An empty list shows only its field,
 * whose button then says what adding does; the title stays for screen readers.
 */
export function EntryList({
  title,
  titleHidden = false,
  entries,
  disabled,
  onRemove,
  field,
}: {
  title: string
  /** When the option opening the list already shows its name; screen readers still hear it. */
  titleHidden?: boolean
  entries: readonly ListEntry[]
  disabled: boolean
  onRemove: (key: string) => void
  field: ReactNode
}) {
  const t = useT()
  const id = useId()
  // Named with its question too: both questions can have a list called "Blocked".
  const question = useContext(QuestionHeading)
  return (
    <section aria-labelledby={question === undefined ? id : `${question} ${id}`} className="flex flex-col">
      <h3 id={id} className={titleHidden || entries.length === 0 ? 'sr-only' : 'pb-2 text-sm font-medium'}>
        {title}
      </h3>
      <ul className={entries.length === 0 ? 'flex flex-col' : 'flex flex-col divide-y border-y'}>
        {entries.map((entry) => (
          <li key={entry.key} className="flex flex-col gap-1 py-2.5">
            <div className="flex items-center gap-2">
              <div className="flex min-w-0 flex-1 flex-col gap-0.5 text-sm">
                <span className="min-w-0 font-medium break-words">{entry.name}</span>
                {entry.detail !== undefined && <span className="text-[0.8rem] break-words text-muted-foreground">{entry.detail}</span>}
              </div>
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
            </div>
            {entry.problem !== undefined && <p className="text-sm text-destructive">{entry.problem}</p>}
          </li>
        ))}
        <li className={entries.length === 0 ? undefined : 'py-1.5'}>{field}</li>
      </ul>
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

export type EntryProblem = 'invalid' | 'duplicate' | 'own' | null

/**
 * Adding an entry, as a list's last row: a quiet "+ Add" that opens a small field. Enter or ✓ adds and leaves the
 * field open for the next; Esc or × clears it and closes. Leaving keeps what's typed, and the page holds Save until
 * it's added or cleared, so nothing typed is lost or added unseen.
 */
export function EntryField({
  label,
  placeholder,
  addLabel,
  startOpen = false,
  value,
  problem,
  disabled,
  unavailable,
  describedBy,
  onChange,
  onAdd,
}: {
  /** The field's name in words, saying which list it adds to. */
  label: string
  /** What may be typed, in plain words. */
  placeholder: string
  /** The closed button's words when the list is empty, saying what adding does; "Add" otherwise. */
  addLabel?: string
  /** Opens at once, for a list just ticked on with nothing on it yet. */
  startOpen?: boolean
  value: string
  problem: string | null
  disabled: boolean
  /** Why nothing can be added here, if so. */
  unavailable?: string
  describedBy?: string
  onChange: (value: string) => void
  onAdd: () => void
}) {
  const t = useT()
  const id = useId()
  const [opened, setOpened] = useState(startOpen)
  const open = opened || value !== '' || problem !== null
  const addRef = useRef<HTMLButtonElement>(null)

  function close() {
    onChange('')
    setOpened(false)
    // Back to the row that opened it, so the keyboard doesn't lose its place.
    requestAnimationFrame(() => addRef.current?.focus())
  }

  function onKeyDown(event: KeyboardEvent<HTMLInputElement>) {
    if (event.key === 'Escape') {
      event.preventDefault()
      close()
      return
    }
    if (event.key !== 'Enter') return
    // Enter adds what's typed and never saves the page.
    event.preventDefault()
    onAdd()
  }

  if (!open) {
    return (
      <UnavailableIf reason={unavailable}>
        <Button
          ref={addRef}
          type="button"
          variant="ghost"
          size="sm"
          className="-ms-2 w-fit text-muted-foreground hover:text-foreground pointer-coarse:min-h-11"
          disabled={disabled}
          aria-describedby={describedBy}
          onClick={() => setOpened(true)}
        >
          <PlusIcon />
          {addLabel ?? t('admin.patterns.add')}
        </Button>
      </UnavailableIf>
    )
  }

  return (
    <div
      className="flex flex-col gap-1.5"
      onBlur={(event) => {
        // Leaving an empty field folds it back to "+ Add"; anything typed stays open until added or cleared.
        if (!event.currentTarget.contains(event.relatedTarget) && value.trim() === '') setOpened(false)
      }}
    >
      <div className="flex items-center gap-1">
        <Input
          autoFocus
          autoComplete="off"
          autoCapitalize="none"
          spellCheck={false}
          disabled={disabled}
          placeholder={placeholder}
          className="h-8 min-w-0 flex-1"
          value={value}
          aria-label={label}
          aria-invalid={problem !== null}
          aria-describedby={[describedBy, problem === null ? undefined : `${id}-problem`].filter(Boolean).join(' ') || undefined}
          onChange={(event) => onChange(event.target.value)}
          onKeyDown={onKeyDown}
        />
        <UnavailableIf reason={value.trim() === '' ? t('admin.patterns.typeFirst') : undefined}>
          <Button type="button" variant="ghost" size="icon-sm" className="pointer-coarse:size-11" disabled={disabled} aria-label={t('admin.patterns.add')} onClick={onAdd}>
            <CheckIcon />
          </Button>
        </UnavailableIf>
        <Button type="button" variant="ghost" size="icon-sm" className="text-muted-foreground hover:text-foreground pointer-coarse:size-11" disabled={disabled} aria-label={t('common.cancel')} onClick={close}>
          <XIcon />
        </Button>
      </div>
      {problem !== null && (
        <p id={`${id}-problem`} role="alert" className="text-sm text-destructive">
          {problem}
        </p>
      )}
    </div>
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
