/**
 * The contacts button at the end of a To, Cc or Bcc row: search, tick several, Add.
 * People already in the field show ticked and can't be added twice.
 */
import { useId, useMemo, useState } from 'react'
import { BookUserIcon, CheckIcon } from 'lucide-react'
import { Button } from '@eigenpost/ui/components/button'
import { Input } from '@eigenpost/ui/components/input'
import { Popover, PopoverContent, PopoverTrigger } from '@eigenpost/ui/components/popover'
import type { Contact } from '@eigenpost/api/types'
import type { Address } from '@/lib/reply'
import { lowerText } from '@eigenpost/i18n/locale-text'
import { cn } from '@eigenpost/ui/lib/utils'
import { useT } from '@/i18n'

export interface ContactsPickerProps {
  /** Which field it adds to, for its name: "To", "Cc" or "Bcc". */
  field: string
  contacts: Contact[]
  /** Addresses already in the field, lower-cased. */
  chosen: ReadonlySet<string>
  onAdd: (addresses: Address[]) => void
  disabled?: boolean
}

export function ContactsPicker({ field, contacts, chosen, onAdd, disabled }: ContactsPickerProps) {
  const t = useT()
  const [open, setOpen] = useState(false)
  const [query, setQuery] = useState('')
  const [ticked, setTicked] = useState<Map<string, Address>>(new Map())
  const listId = useId()

  // One entry per address, so a contact with two addresses offers both.
  const entries = useMemo(() => {
    // Names lowercase by the language's rules (Turkish İ and I); addresses are ASCII.
    const typed = query.trim()
    const nameQuery = lowerText(typed)
    const addressQuery = typed.toLowerCase()
    return contacts.flatMap((contact) =>
      contact.addresses
        .filter((address) => !typed || lowerText(contact.name).includes(nameQuery) || address.includes(addressQuery))
        .map((address) => ({ key: `${contact.id}:${address}`, name: contact.name, email: address })),
    )
  }, [contacts, query])

  function toggle(entry: { name: string; email: string }) {
    if (chosen.has(entry.email)) return
    setTicked((previous) => {
      const next = new Map(previous)
      if (next.has(entry.email)) next.delete(entry.email)
      else next.set(entry.email, { name: entry.name, email: entry.email })
      return next
    })
  }

  function close(nextOpen: boolean) {
    setOpen(nextOpen)
    if (!nextOpen) {
      setQuery('')
      setTicked(new Map())
    }
  }

  return (
    <Popover open={open} onOpenChange={close}>
      <PopoverTrigger
        render={
          <Button
            type="button"
            variant="ghost"
            size="icon-xs"
            disabled={disabled}
            aria-label={t('compose.contacts.open', { field })}
            title={t('compose.contacts.title')}
            className="shrink-0 text-muted-foreground hover:text-foreground"
          />
        }
      >
        <BookUserIcon />
      </PopoverTrigger>
      <PopoverContent className="flex w-80 flex-col gap-2 p-2">
        <Input
          autoFocus
          type="search"
          aria-label={t('compose.contacts.search')}
          aria-controls={listId}
          placeholder={t('compose.contacts.searchPlaceholder')}
          value={query}
          onChange={(event) => setQuery(event.target.value)}
          onKeyDown={(event) => {
            if (event.key === 'Enter') {
              event.preventDefault()
              if (ticked.size > 0) {
                onAdd([...ticked.values()])
                close(false)
              }
            }
          }}
        />
        {contacts.length === 0 ? (
          <p className="px-1 py-2 text-sm text-muted-foreground">{t('compose.contacts.empty')}</p>
        ) : (
          <ul id={listId} aria-label={t('compose.contacts.title')} className="flex max-h-72 flex-col overflow-y-auto">
            {entries.map((entry) => {
              const already = chosen.has(entry.email)
              const isTicked = already || ticked.has(entry.email)
              return (
                <li key={entry.key}>
                  <button
                    type="button"
                    role="checkbox"
                    aria-checked={isTicked}
                    aria-disabled={already}
                    onClick={() => toggle(entry)}
                    className={cn(
                      'flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-start text-sm outline-none hover:bg-muted focus-visible:bg-muted',
                      already && 'opacity-60',
                    )}
                  >
                    <span
                      aria-hidden
                      className={cn(
                        'flex size-4 shrink-0 items-center justify-center rounded border',
                        isTicked && 'border-primary bg-primary text-primary-foreground',
                      )}
                    >
                      {isTicked && <CheckIcon className="size-3" />}
                    </span>
                    <span className="flex min-w-0 flex-col">
                      <span dir="auto" className="truncate font-medium">{entry.name || entry.email}</span>
                      {entry.name && <span dir="auto" className="truncate text-xs text-muted-foreground">{entry.email}</span>}
                    </span>
                  </button>
                </li>
              )
            })}
            {entries.length === 0 && <li className="px-2 py-1.5 text-sm text-muted-foreground">{t('compose.contacts.noMatches')}</li>}
          </ul>
        )}
        <Button
          type="button"
          size="sm"
          disabled={ticked.size === 0}
          onClick={() => {
            onAdd([...ticked.values()])
            close(false)
          }}
        >
          {ticked.size === 0 ? t('compose.contacts.add') : t('compose.contacts.addCount', { count: ticked.size })}
        </Button>
      </PopoverContent>
    </Popover>
  )
}
