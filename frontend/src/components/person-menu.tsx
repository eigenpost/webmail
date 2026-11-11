/**
 * The menu on a person in a message's header: what you do with them (contacts, their address,
 * a search for it). Each item goes through the same action as elsewhere in the app.
 */
import { useState, type ReactElement } from 'react'
import { useLocation, useNavigate } from 'react-router'
import { CopyIcon, PenSquareIcon, SearchIcon, UserPenIcon, UserPlusIcon } from 'lucide-react'
import { ContactDialog, type Editing } from '@/components/contacts-settings-section'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { useAddContact } from '@/hooks/use-add-contact'
import { useCopyText } from '@/hooks/use-copy-text'
import { contactsChanged, useContacts } from '@/hooks/use-contacts'
import type { Contact } from '@/lib/api-types'
import { withSearch } from '@/lib/mail-route'

export function PersonMenu({
  person,
  own,
  trigger,
  contextOnly = false,
  onWrite,
}: {
  person: { name: string; email: string }
  /** The person's own address: nothing to add or trust. */
  own: boolean
  /** The element that opens the menu (the sender's name). */
  trigger: ReactElement
  /** Opens on right-click only, so a click keeps selecting text (names in the details). */
  contextOnly?: boolean
  /** New message: compose to this person. */
  onWrite?: (person: { name: string; email: string }) => void
}) {
  const [editing, setEditing] = useState<Editing>(null)
  const [open, setOpen] = useState(false)
  // A right-click opens the menu at the pointer; a click opens it under the name.
  const [point, setPoint] = useState<{ x: number; y: number } | null>(null)
  return (
    <>
      <span
        className="contents"
        onContextMenu={(event) => {
          // This person's menu, not the message's around it.
          event.preventDefault()
          event.stopPropagation()
          setPoint({ x: event.clientX, y: event.clientY })
          setOpen(true)
        }}
      >
        <DropdownMenu
          open={open}
          onOpenChange={(next) => {
            setOpen(next)
            if (!next) setPoint(null)
          }}
        >
          {contextOnly ? trigger : <DropdownMenuTrigger render={trigger} />}
          <DropdownMenuContent
            align="start"
            className="w-auto"
            sideOffset={point ? 0 : undefined}
            anchor={point ? { getBoundingClientRect: () => new DOMRect(point.x, point.y, 0, 0) } : undefined}
          >
            <PersonMenuItems person={person} own={own} onWrite={onWrite} onEdit={(contact) => setEditing({ contact })} />
          </DropdownMenuContent>
        </DropdownMenu>
      </span>
      <ContactDialog
        editing={editing}
        onClose={() => setEditing(null)}
        onSaved={() => {
          setEditing(null)
          contactsChanged()
        }}
      />
    </>
  )
}

/** The items, mounted only while the menu is open: the contacts and trusted senders they
 * read load when someone looks, not with every message. */
function PersonMenuItems({
  person,
  own,
  onWrite,
  onEdit,
}: {
  person: { name: string; email: string }
  own: boolean
  onWrite?: (person: { name: string; email: string }) => void
  onEdit: (contact: Contact) => void
}) {
  const contacts = useContacts()
  const add = useAddContact()
  const copy = useCopyText()
  const navigate = useNavigate()
  const location = useLocation()
  const address = person.email.trim().toLowerCase()
  const contact = contacts.find((entry) => entry.addresses.includes(address)) ?? null

  function handleSearch() {
    navigate(location.pathname + withSearch(location.search, { query: address, scope: 'all_folders' }))
  }

  return (
    <>
      {onWrite && (
        <>
          <DropdownMenuItem onClick={() => onWrite(person)}>
            <PenSquareIcon />
            New message
          </DropdownMenuItem>
          <DropdownMenuSeparator />
        </>
      )}
      {!own &&
        (contact ? (
          <DropdownMenuItem onClick={() => onEdit(contact)}>
            <UserPenIcon />
            Edit contact…
          </DropdownMenuItem>
        ) : (
          <DropdownMenuItem onClick={() => void add?.({ name: person.name, email: address })}>
            <UserPlusIcon />
            Add to contacts
          </DropdownMenuItem>
        ))}
      <DropdownMenuItem onClick={() => void copy(person.email)}>
        <CopyIcon />
        Copy address
      </DropdownMenuItem>
      <DropdownMenuItem onClick={handleSearch}>
        <SearchIcon />
        Search this address
      </DropdownMenuItem>
    </>
  )
}
