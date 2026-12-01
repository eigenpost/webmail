import { useRef, useState } from 'react'
import { Label } from '@imapio/ui/components/label'
import {
  Combobox,
  ComboboxChip,
  ComboboxChips,
  ComboboxChipsInput,
  ComboboxContent,
  ComboboxEmpty,
  ComboboxItem,
  ComboboxList,
  ComboboxValue,
} from '@imapio/ui/components/combobox'
import { useT } from '@/i18n'

/**
 * Chips picked in a searchable list, each with its own Remove: web addresses, mail domains, people.
 * With `accepts`, a typed value it takes is offered too, for a name the list doesn't know yet.
 */
export function ChipPicker({
  id,
  label,
  values,
  choices,
  accepts,
  error,
  onChange,
  disabled,
}: {
  id: string
  label: string
  values: readonly string[]
  choices: readonly string[]
  accepts?: (typed: string) => boolean
  error: string | null
  onChange: (values: string[]) => void
  disabled?: boolean
}) {
  const t = useT()
  const anchor = useRef<HTMLDivElement>(null)
  const [query, setQuery] = useState('')
  const typed = query.trim().toLowerCase()
  const offered = accepts !== undefined && typed !== '' && accepts(typed) && !choices.includes(typed) && !values.includes(typed) ? [typed] : []
  return (
    <div className="flex flex-col gap-1.5">
      <Label htmlFor={id}>{label}</Label>
      <Combobox
        multiple
        items={[...offered, ...choices]}
        value={[...values]}
        disabled={disabled}
        inputValue={query}
        onInputValueChange={setQuery}
        onValueChange={(next: string[]) => {
          onChange(next)
          setQuery('')
        }}
      >
        <ComboboxChips ref={anchor}>
          <ComboboxValue>
            {(selected: string[]) => (
              <>
                {selected.map((value) => (
                  <ComboboxChip key={value} removeLabel={t('admin.patterns.remove', { value })}>
                    <span dir="ltr" className="font-mono">
                      {value}
                    </span>
                  </ComboboxChip>
                ))}
                <ComboboxChipsInput
                  id={id}
                  dir="ltr"
                  autoComplete="off"
                  spellCheck={false}
                  aria-invalid={error !== null || undefined}
                  aria-describedby={error !== null ? `${id}-error` : undefined}
                  placeholder={selected.length === 0 ? t('admin.brands.add') : undefined}
                />
              </>
            )}
          </ComboboxValue>
        </ComboboxChips>
        <ComboboxContent anchor={anchor}>
          <ComboboxEmpty>{t('admin.noMatch')}</ComboboxEmpty>
          <ComboboxList>
            {(item: string) => (
              <ComboboxItem key={item} value={item}>
                <span dir="ltr" className="min-w-0 truncate">
                  {item}
                </span>
              </ComboboxItem>
            )}
          </ComboboxList>
        </ComboboxContent>
      </Combobox>
      {error !== null && (
        <p id={`${id}-error`} role="alert" className="text-sm text-destructive">
          {error}
        </p>
      )}
    </div>
  )
}
