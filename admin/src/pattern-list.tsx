/**
 * A list of names edited as chips: each with its own Remove, and a field to add more. Typing a comma,
 * a space or Enter adds what's typed; a pasted list adds every entry. Used for who may sign in, add
 * mailboxes or connect assistants, and for host names.
 */
import { useId, useState, type ClipboardEvent, type KeyboardEvent } from 'react'
import { XIcon } from 'lucide-react'
import { Button } from '@imapio/ui/components/button'
import { Input } from '@imapio/ui/components/input'
import { Label } from '@imapio/ui/components/label'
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
  autoFocus,
  error,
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
  autoFocus?: boolean
  /** The server's refusal of the list as a whole, shown under it until the list changes. */
  error?: string
}) {
  const t = useT()
  const id = useId()
  const [draft, setDraft] = useState('')
  const [invalid, setInvalid] = useState<string | null>(null)

  /** Adds each entry of `text`; anything invalid stays in the field to be fixed. */
  function add(text: string): boolean {
    const entries = text
      .split(/[\s,;]+/)
      .map((entry) => entry.trim().toLowerCase())
      .filter(Boolean)
    if (entries.length === 0) return true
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
      if (draft.trim() === '' && event.key === 'Enter') return
      event.preventDefault()
      add(draft)
    } else if (event.key === 'Backspace' && draft === '' && values.length > 0) {
      onChange(values.slice(0, -1))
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
        <ul aria-label={label} className="flex flex-wrap gap-1.5">
          {values.map((value) => (
            <li
              key={value}
              className="flex max-w-full min-w-0 items-center gap-0.5 rounded-md bg-muted py-0.5 ps-2 pe-0.5 text-sm"
            >
              <span dir="ltr" className="min-w-0 truncate font-mono text-xs" title={value}>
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
          className="min-w-0 flex-1 font-mono"
          value={draft}
          aria-invalid={invalid !== null || error !== undefined}
          aria-describedby={invalid !== null || error !== undefined ? `${id}-error` : undefined}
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
        <Button type="button" variant="outline" disabled={disabled || draft.trim() === ''} onClick={() => add(draft)}>
          {t('admin.patterns.add')}
        </Button>
      </div>
      {(invalid !== null || error !== undefined) && (
        <p id={`${id}-error`} role="alert" className="text-sm text-destructive">
          {invalid !== null ? invalidText : error}
        </p>
      )}
    </div>
  )
}
