/**
 * A list of names edited as chips: each with its own Remove, and a field to add more. Typing a comma,
 * a space or Enter adds what's typed; a pasted list adds every entry. Enter never submits the form
 * around it, and Backspace never removes a chip: only its own Remove does. Used for who may sign in,
 * add mailboxes or connect assistants, and for host names.
 */
import { useEffect, useEffectEvent, useId, useState, type ClipboardEvent, type KeyboardEvent } from 'react'
import { XIcon } from 'lucide-react'
import { Button } from '@imapio/ui/components/button'
import { Input } from '@imapio/ui/components/input'
import { Label } from '@imapio/ui/components/label'
import { UnavailableIf } from '@imapio/ui/components/unavailable'
import { useT } from '@/i18n'
import { isPattern } from '@/patterns'

export function PatternList({
  label,
  values,
  onChange,
  valid = isPattern,
  invalidText,
  emptyText,
  marked,
  markLabel,
  disabled,
  disabledReason,
  autoFocus,
  error,
  placeholder,
  hint,
  context,
  onInvalidChange,
}: {
  label: string
  values: readonly string[]
  onChange: (values: string[]) => void
  valid?: (value: string) => boolean
  /** The line under the field when what's typed isn't a name this list takes. */
  invalidText: string
  /** What an empty list means, shown in its place: "Anyone", "None". */
  emptyText?: string
  /** An entry to tag, with `markLabel`: the host this page is open on. */
  marked?: string
  markLabel?: string
  disabled?: boolean
  /** Why the list can't be edited while `disabled`, shown under it. */
  disabledReason?: string
  autoFocus?: boolean
  /** The server's refusal of the list as a whole, shown under it until the list changes. */
  error?: string
  /** What an entry looks like, in the empty field. */
  placeholder?: string
  /** A short rule of the list, under it. */
  hint?: string
  /** What the list belongs to, added to its name for screen readers where several lists share a label. */
  context?: string
  /** Whether the field holds an entry the list refused, so the form can hold Save until it's fixed. */
  onInvalidChange?: (invalid: boolean) => void
}) {
  const t = useT()
  const id = useId()
  const [draft, setDraft] = useState('')
  const [invalid, setInvalid] = useState<string | null>(null)
  const name = context === undefined ? label : t('admin.patterns.inContext', { label, context })
  const reason = disabled ? disabledReason : undefined
  const message = invalid !== null ? invalidText : (error ?? reason)
  const messageTone = invalid !== null || error !== undefined ? 'text-destructive' : 'text-muted-foreground'

  const refused = invalid !== null
  const reportInvalid = useEffectEvent((value: boolean) => onInvalidChange?.(value))
  useEffect(() => reportInvalid(refused), [refused])

  /** Adds each entry of `text`; anything invalid stays in the field to be fixed. */
  function add(text: string): boolean {
    const entries = text
      .split(/[\s,;]+/)
      .map((entry) => entry.trim().toLowerCase())
      .filter(Boolean)
    if (entries.length === 0) {
      setInvalid(null)
      return true
    }
    const bad = entries.filter((entry) => !valid(entry))
    const next = [...values]
    for (const entry of entries) {
      if (valid(entry) && !next.includes(entry)) next.push(entry)
    }
    if (next.length !== values.length) onChange(next)
    setInvalid(bad.length > 0 ? bad.join(' ') : null)
    setDraft(bad.join(' '))
    return bad.length === 0
  }

  function onKeyDown(event: KeyboardEvent<HTMLInputElement>) {
    if (event.key === 'Enter' || event.key === ',' || event.key === ' ') {
      // Enter adds what's typed and never saves the form around the list, even with nothing typed.
      event.preventDefault()
      if (draft.trim() !== '') add(draft)
    }
  }

  function onPaste(event: ClipboardEvent<HTMLInputElement>) {
    const text = event.clipboardData.getData('text')
    if (!/[\s,;]/.test(text.trim())) return
    event.preventDefault()
    add(`${draft} ${text}`)
  }

  return (
    <div className="flex flex-col gap-1.5">
      <Label htmlFor={`${id}-input`}>{label}</Label>
      {values.length === 0 && emptyText !== undefined && <p className="text-sm text-muted-foreground">{emptyText}</p>}
      {values.length > 0 && (
        <ul aria-label={name} className="flex flex-wrap gap-1.5">
          {values.map((value) => (
            <li
              key={value}
              className="flex max-w-full min-w-0 items-center gap-0.5 rounded-md bg-muted py-0.5 ps-2 pe-0.5 text-sm"
            >
              {/* A long name wraps rather than hiding behind a hover a finger can't make. */}
              <span dir="ltr" className="min-w-0 font-mono text-xs break-all">
                {value}
              </span>
              {value === marked && markLabel !== undefined && (
                <span className="ms-1 shrink-0 rounded-sm bg-background px-1 text-[0.6875rem] leading-4 font-medium text-muted-foreground">{markLabel}</span>
              )}
              <Button
                type="button"
                variant="ghost"
                size="icon-xs"
                className="shrink-0 text-muted-foreground hover:text-foreground pointer-coarse:size-11"
                disabled={disabled}
                aria-label={t('admin.patterns.remove', { value })}
                onClick={() => onChange(values.filter((item) => item !== value))}
              >
                <XIcon />
              </Button>
            </li>
          ))}
        </ul>
      )}
      <div className="flex gap-2">
        <Input
          id={`${id}-input`}
          dir="ltr"
          autoComplete="off"
          autoCapitalize="none"
          spellCheck={false}
          autoFocus={autoFocus}
          disabled={disabled}
          placeholder={placeholder}
          className="min-w-0 flex-1 font-mono"
          value={draft}
          aria-label={t('admin.patterns.addTo', { list: name })}
          aria-invalid={invalid !== null || error !== undefined}
          aria-describedby={[message !== undefined ? `${id}-message` : null, hint !== undefined ? `${id}-hint` : null].filter(Boolean).join(' ') || undefined}
          onChange={(event) => {
            setDraft(event.target.value)
            setInvalid(null)
          }}
          onKeyDown={onKeyDown}
          onPaste={onPaste}
          // What's typed and left counts, so Save never drops it silently.
          onBlur={() => {
            if (draft.trim() !== '') add(draft)
          }}
        />
        <UnavailableIf reason={disabled ? reason : draft.trim() === '' ? t('admin.patterns.typeFirst') : undefined}>
          <Button type="button" variant="outline" disabled={disabled && reason === undefined} onClick={() => add(draft)}>
            {t('admin.patterns.add')}
          </Button>
        </UnavailableIf>
      </div>
      {message !== undefined && (
        <p id={`${id}-message`} role={invalid !== null || error !== undefined ? 'alert' : undefined} className={`text-sm ${messageTone}`}>
          {message}
        </p>
      )}
      {hint !== undefined && (
        <p id={`${id}-hint`} className="text-sm text-muted-foreground">
          {hint}
        </p>
      )}
    </div>
  )
}
