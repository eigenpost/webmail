/**
 * The pieces Accounts and a domain's Access page share, so the two read as one tool: a group's heading, a row with
 * its one choice, what a service row covers (and its set-up line), the field adding an address or domain, and the
 * leave guard both pages ask before unsaved changes go.
 */
import { useId, useState, type KeyboardEvent, type ReactNode } from 'react'
import { useNavigate } from 'react-router'
import { XIcon } from 'lucide-react'
import type { ExternalService } from '@imapio/api/types'
import { Button } from '@imapio/ui/components/button'
import { Input } from '@imapio/ui/components/input'
import { UnavailableIf } from '@imapio/ui/components/unavailable'
import { ConfirmDialog, Segmented } from '@/sections/admin-shared'
import { SERVICE_ADDRESSES, SERVICE_NAME, isSignInProvider } from '@/access-rules'
import { useLeaveGuard } from '@/use-leave-guard'
import { useT } from '@/i18n'

/** A group of rows: its heading (and a short line under it), then the rows. */
export function AccessGroup({ level = 'h2', title, hint, children }: { level?: 'h2' | 'h3'; title: string; hint?: string; children: ReactNode }) {
  const id = useId()
  const Heading = level
  return (
    <section aria-labelledby={id} className="flex flex-col">
      <div className="flex flex-col gap-0.5 pb-2">
        <Heading id={id} className="text-sm font-semibold">
          {title}
        </Heading>
        {hint !== undefined && <p className="text-[0.8rem] text-muted-foreground">{hint}</p>}
      </div>
      <ul className="flex flex-col divide-y border-y">{children}</ul>
    </section>
  )
}

/**
 * One plain question and its answers, one line each with what it means under it. An answer that can't be chosen
 * says why in its place. Nothing chosen (`null`) leaves every answer unchecked; the page says what decides instead.
 * Anything the chosen answer needs said, a warning or a list, comes after the answers.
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
  options: ReadonlyArray<{ value: A; label: string; detail?: string; unavailable?: string }>
  disabled: boolean
  onChoose: (answer: A) => void
  children?: ReactNode
}) {
  const id = useId()
  return (
    <fieldset className="flex min-w-0 flex-col gap-3">
      <legend className="contents">
        <span className="text-base font-semibold">{question}</span>
      </legend>
      {hint !== undefined && <div className="-mt-2 text-[0.8rem] text-muted-foreground">{hint}</div>}
      <div className="flex flex-col">
        {options.map((option) => {
          const detail = option.unavailable ?? option.detail
          const off = disabled || option.unavailable !== undefined
          return (
            <label key={option.value} className={`flex items-start gap-3 py-2 ${off ? 'cursor-not-allowed opacity-60' : 'cursor-pointer'}`}>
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
          )
        })}
      </div>
      {children}
    </fieldset>
  )
}

/** One row: its name and what it covers, its one choice beside it (under it when narrow), Remove when it has one. */
export function ChoiceRow<C extends string>({
  label,
  name,
  detail,
  value,
  options,
  disabled,
  describedBy,
  invalid = false,
  remove,
  below,
  onChoose,
}: {
  /** The row's name in words, naming its choice. */
  label: string
  /** The row's name as shown, when not `label`. */
  name?: ReactNode
  /** Under the name: what the row covers. */
  detail?: ReactNode
  value: C | null
  options: ReadonlyArray<{ value: C; label: string; disabled?: boolean }>
  disabled: boolean
  describedBy?: string
  invalid?: boolean
  /** Removes an entry added here. */
  remove?: { label: string; onRemove: () => void }
  /** Under the row: a line saying it would lock someone out, or a set-up. */
  below?: ReactNode
  onChoose: (choice: C) => void
}) {
  return (
    <li className="flex flex-col gap-2 py-3">
      <div className="flex flex-wrap items-center gap-x-2 gap-y-2">
        <div className="flex min-w-0 flex-1 basis-48 flex-col gap-0.5 text-sm">
          <div className="flex min-w-0 items-center gap-1">
            <span className="min-w-0 font-medium break-words">{name ?? label}</span>
            {/* Beside the name, so every row's choice ends at the same edge. */}
            {remove !== undefined && (
              <Button
                type="button"
                variant="ghost"
                size="icon-xs"
                className="shrink-0 text-muted-foreground hover:text-foreground pointer-coarse:size-11"
                disabled={disabled}
                aria-label={remove.label}
                onClick={remove.onRemove}
              >
                <XIcon />
              </Button>
            )}
          </div>
          {detail !== undefined && <span className="text-[0.8rem] break-words text-muted-foreground">{detail}</span>}
        </div>
        <Segmented<C> label={label} value={value} disabled={disabled} invalid={invalid} describedBy={describedBy} options={options} onChange={onChoose} />
      </div>
      {below}
    </li>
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
 * The field adding an entry. Enter or Add adds it; leaving the field keeps what's typed, and the page holds Save
 * until it's added or cleared, so nothing typed is lost or added unseen.
 */
export function EntryField({
  label,
  placeholder,
  value,
  problem,
  disabled,
  unavailable,
  describedBy,
  onChange,
  onAdd,
}: {
  label: string
  placeholder: string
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
  function onKeyDown(event: KeyboardEvent<HTMLInputElement>) {
    if (event.key !== 'Enter') return
    // Enter adds what's typed and never saves the page.
    event.preventDefault()
    onAdd()
  }
  return (
    <div className="flex flex-col gap-1.5 pt-3">
      <div className="flex gap-2">
        <Input
          dir="ltr"
          autoComplete="off"
          autoCapitalize="none"
          spellCheck={false}
          disabled={disabled || unavailable !== undefined}
          placeholder={placeholder}
          className="min-w-0 flex-1 font-mono"
          value={value}
          aria-label={label}
          aria-invalid={problem !== null}
          aria-describedby={[describedBy, problem === null ? undefined : `${id}-problem`].filter(Boolean).join(' ') || undefined}
          onChange={(event) => onChange(event.target.value)}
          onKeyDown={onKeyDown}
        />
        <UnavailableIf reason={unavailable ?? (value.trim() === '' ? t('admin.patterns.typeFirst') : undefined)}>
          <Button type="button" variant="outline" disabled={disabled} onClick={onAdd}>
            {t('admin.patterns.add')}
          </Button>
        </UnavailableIf>
      </div>
      {problem !== null && (
        <p id={`${id}-problem`} role="alert" className="text-sm text-destructive">
          {problem}
        </p>
      )}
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
