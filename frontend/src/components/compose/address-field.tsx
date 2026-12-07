/**
 * To, Cc or Bcc as chips with suggestions:
 * base-ui's Combobox in multiple mode. From two typed characters, up to 8 people from the
 * account's recent mail are suggested; ↑/↓ move, Enter or Tab picks, Esc closes. A typed
 * or pasted address becomes a chip at a comma, semicolon, Enter or on leaving the field;
 * Backspace in an empty field removes the last chip. The field reports its value as one
 * address list (chips, then any text not yet a chip), as compose sends it.
 */
import { useMemo, useRef, useState, type ReactNode, type Ref } from 'react'
import { Combobox } from '@base-ui/react/combobox'
import { CopyIcon, PencilIcon, UserPlusIcon, XIcon } from 'lucide-react'
import { ActionMenu } from '@/components/action-menu'
import { useAddContact } from '@/hooks/use-add-contact'
import { useCopyText } from '@eigenpost/ui/hooks/use-copy-text'
import type { Contact, Correspondent } from '@eigenpost/api/types'
import { ContactsPicker } from '@/components/compose/contacts-picker'
import { formatAddress, formatAddressList, parseAddressList, type Address } from '@/lib/reply'
import { suggest } from '@/hooks/use-correspondents'
import { cn } from '@eigenpost/ui/lib/utils'
import { useT } from '@/i18n'

export interface AddressFieldProps {
  id: string
  /** The starting address list; read once. */
  defaultValue: string
  onChange: (value: string) => void
  correspondents: Correspondent[]
  disabled?: boolean
  inputRef?: Ref<HTMLInputElement>
  className?: string
  /** With these, a contacts button at the end of the field; `label` names it. */
  contacts?: Contact[]
  label?: string
  /** Something shown before a chip's name (a guest's answer in the event editor). */
  chipStart?: (chip: Address) => ReactNode
  /** A chip's tooltip; its address by default. */
  chipTitle?: (chip: Address) => string
}

const sameAddress = (a: Address, b: Address) => a.email.toLowerCase() === b.email.toLowerCase()

/** The addresses in `text`; empty when it holds none. */
function addressesIn(text: string): Address[] {
  return parseAddressList(text).filter((address) => address.email.includes('@'))
}

export function AddressField({
  id,
  defaultValue,
  onChange,
  correspondents,
  disabled,
  inputRef,
  className,
  contacts,
  label,
  chipStart,
  chipTitle,
}: AddressFieldProps) {
  const t = useT()
  const addContact = useAddContact()
  const copyAddress = useCopyText()
  const [chips, setChips] = useState<Address[]>(() => addressesIn(defaultValue))
  const [pending, setPending] = useState('')
  const [open, setOpen] = useState(false)
  const highlighted = useRef<Address | undefined>(undefined)
  // The chips as last set: base-ui clears the input right after a pick, in the same
  // event, while this render's `chips` is still the list before it.
  const latestChips = useRef(chips)

  const items = useMemo<Address[]>(() => {
    const chosen = new Set(chips.map((chip) => chip.email.toLowerCase()))
    return suggest(correspondents, pending, chosen).map((person) => ({ name: person.name, email: person.address }))
  }, [correspondents, pending, chips])

  function report(nextChips: Address[], nextPending: string) {
    const list = formatAddressList(nextChips)
    const text = nextPending.trim()
    onChange(list && text ? `${list}, ${text}` : list || text)
  }

  function update(nextChips: Address[], nextPending: string) {
    latestChips.current = nextChips
    setChips(nextChips)
    setPending(nextPending)
    report(nextChips, nextPending)
  }

  /** Turns the typed text into chips when it holds addresses; leaves it otherwise. */
  function commitPending(text = pending): boolean {
    const found = addressesIn(text)
    if (found.length === 0) return false
    const added = found.filter((address) => !chips.some((chip) => sameAddress(chip, address)))
    update([...chips, ...added], '')
    setOpen(false)
    return true
  }

  /** Edit: the chip goes back into the field as text, to change and commit again. */
  function editChip(chip: Address) {
    update(
      chips.filter((other) => other !== chip),
      formatAddress(chip),
    )
    requestAnimationFrame(() => document.getElementById(id)?.focus())
  }

  function pick(address: Address) {
    update(chips.some((chip) => sameAddress(chip, address)) ? chips : [...chips, address], '')
    setOpen(false)
  }

  function handleKeyDown(event: React.KeyboardEvent<HTMLInputElement>) {
    if (event.ctrlKey || event.metaKey || event.altKey) return
    if (event.key === ',' || event.key === ';') {
      if (commitPending()) event.preventDefault()
      return
    }
    if (event.key === 'Tab' && open && highlighted.current) {
      event.preventDefault()
      pick(highlighted.current)
      return
    }
    if (event.key === 'Enter' && !(open && highlighted.current)) {
      // Enter in an address field never sends; it makes the typed address a chip.
      event.preventDefault()
      commitPending()
      return
    }
    if (event.key === 'Backspace' && pending === '' && chips.length > 0) {
      event.preventDefault()
      update(chips.slice(0, -1), '')
    }
  }

  function handlePaste(event: React.ClipboardEvent<HTMLInputElement>) {
    const text = event.clipboardData.getData('text')
    if (!/[,;\n]/.test(text)) return
    event.preventDefault()
    if (!commitPending(`${pending}${text}`)) {
      setPending(`${pending}${text}`)
      report(chips, `${pending}${text}`)
    }
  }

  const chosen = useMemo(() => new Set(chips.map((chip) => chip.email.toLowerCase())), [chips])

  return (
    <>
    <Combobox.Root<Address, true>
      multiple
      items={items}
      filter={null}
      value={chips}
      onValueChange={(next) => update(next, '')}
      inputValue={pending}
      onInputValueChange={(next) => {
        setPending(next)
        report(latestChips.current, next)
        setOpen(next.trim().length >= 2)
      }}
      open={open && items.length > 0}
      // Typing opens it (two characters); base-ui only closes it (Esc, a pick, leaving).
      onOpenChange={(next) => {
        if (!next) setOpen(false)
      }}
      onItemHighlighted={(item) => {
        highlighted.current = item
      }}
      itemToStringLabel={formatAddress}
      itemToStringValue={(address) => address.email}
      isItemEqualToValue={sameAddress}
      autoHighlight
      disabled={disabled}
    >
      <Combobox.Chips
        className={cn(
          'flex min-h-8 min-w-0 flex-1 flex-wrap items-center gap-1 bg-transparent py-1 text-sm pointer-coarse:min-h-11 pointer-coarse:py-0',
          className,
        )}
      >
        {chips.map((chip) => (
          <ActionMenu
            key={chip.email.toLowerCase()}
            groups={[
              [
                { id: 'copy', label: t('compose.address.copy'), icon: <CopyIcon />, run: () => void copyAddress(chip.email) },
                { id: 'edit', label: t('compose.address.edit'), icon: <PencilIcon />, run: () => editChip(chip) },
                ...(addContact && contacts && !contacts.some((contact) => contact.addresses.includes(chip.email.toLowerCase()))
                  ? [{ id: 'add', label: t('compose.address.addToContacts'), icon: <UserPlusIcon />, run: () => void addContact(chip) }]
                  : []),
              ],
              [{ id: 'remove', label: t('compose.address.remove'), icon: <XIcon />, run: () => update(chips.filter((other) => other !== chip), pending) }],
            ]}
          >
          {/* Capped short of the full row so the empty input (min-w-8 plus the gap) still fits
              beside a lone chip on a phone. The floor keeps a few characters of the name readable
              in a narrow tile: a min-width beats the cap, so there the input wraps to its own line
              instead of squeezing the chip. The floor never exceeds the row itself. */}
          <Combobox.Chip
            className="flex min-w-[min(5rem,100%)] max-w-[calc(100%-2.25rem)] items-center gap-0.5 rounded-md bg-muted py-0.5 pe-0.5 ps-2 text-xs pointer-coarse:min-w-[min(6.5rem,100%)]"
            title={chipTitle ? chipTitle(chip) : chip.email}
          >
            {chipStart?.(chip)}
            <span dir="auto" className="truncate">{chip.name || chip.email}</span>
            <Combobox.ChipRemove
              aria-label={t('compose.address.removeNamed', { address: chip.email })}
              className="flex size-5 shrink-0 items-center justify-center rounded text-muted-foreground outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring pointer-coarse:size-11"
            >
              <XIcon className="size-3" />
            </Combobox.ChipRemove>
          </Combobox.Chip>
          </ActionMenu>
        ))}
        <Combobox.Input
          id={id}
          ref={inputRef}
          onKeyDown={handleKeyDown}
          onPaste={handlePaste}
          onBlur={() => commitPending()}
          dir="auto"
          // Narrow while empty so it shares a line with the chips; once something is typed it
          // needs room to show the address, so it moves to its own line if the chips leave too little.
          className={cn(
            'h-6 flex-1 bg-transparent px-1 outline-none pointer-coarse:h-11',
            pending ? 'min-w-24' : 'min-w-8',
          )}
        />
      </Combobox.Chips>
      <Combobox.Portal>
        <Combobox.Positioner sideOffset={4} align="start" className="z-50">
          <Combobox.Popup className="max-h-72 min-w-64 overflow-y-auto rounded-lg border bg-popover p-1 text-popover-foreground shadow-md">
            <Combobox.List>
              {(item: Address) => (
                <Combobox.Item
                  key={item.email}
                  value={item}
                  className="flex cursor-default flex-col rounded-md px-2 py-1.5 text-sm outline-none select-none data-[highlighted]:bg-muted pointer-coarse:min-h-11"
                >
                  <span dir="auto" className="truncate font-medium">{item.name || item.email}</span>
                  {item.name && <span dir="auto" className="truncate text-xs text-muted-foreground">{item.email}</span>}
                </Combobox.Item>
              )}
            </Combobox.List>
          </Combobox.Popup>
        </Combobox.Positioner>
      </Combobox.Portal>
    </Combobox.Root>
    {contacts && (
      <ContactsPicker
        field={label ?? t('compose.to')}
        contacts={contacts}
        chosen={chosen}
        disabled={disabled}
        onAdd={(added) => {
          const fresh = added.filter((address) => !chips.some((chip) => sameAddress(chip, address)))
          update([...latestChips.current, ...fresh], pending)
        }}
      />
    )}
    </>
  )
}
