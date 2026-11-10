/**
 * The menu on a message's sender: what you can do with that person. Each item goes through
 * the same action as elsewhere in the app (Settings → Contacts, Load images, the search box).
 */
import { useState, type ReactElement } from 'react'
import { useLocation, useNavigate } from 'react-router'
import { CopyIcon, ImageIcon, ImageOffIcon, SearchIcon, UserPenIcon, UserPlusIcon } from 'lucide-react'
import { ContactDialog, type Editing } from '@/components/contacts-settings-section'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { useNotify } from '@/context/notify-context'
import { isTrusted, useTrustedSenders } from '@/context/trusted-senders-context'
import { contactsChanged, useContacts } from '@/hooks/use-contacts'
import { ApiError, addContact } from '@/lib/api'
import type { Contact } from '@/lib/api-types'
import { withSearch } from '@/lib/mail-route'

function errorText(err: unknown): string {
  return err instanceof ApiError && err.message ? err.message : 'Something went wrong'
}

export function PersonMenu({
  person,
  own,
  trigger,
}: {
  person: { name: string; email: string }
  /** The person's own address: nothing to add or trust. */
  own: boolean
  /** The element that opens the menu (the sender's name). */
  trigger: ReactElement
}) {
  const [editing, setEditing] = useState<Editing>(null)
  return (
    <>
      <DropdownMenu>
        <DropdownMenuTrigger render={trigger} />
        <DropdownMenuContent align="start" className="w-auto">
          <PersonMenuItems person={person} own={own} onEdit={(contact) => setEditing({ contact })} />
        </DropdownMenuContent>
      </DropdownMenu>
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
  onEdit,
}: {
  person: { name: string; email: string }
  own: boolean
  onEdit: (contact: Contact) => void
}) {
  const contacts = useContacts()
  const trusted = useTrustedSenders()
  const notify = useNotify()
  const navigate = useNavigate()
  const location = useLocation()
  const address = person.email.trim().toLowerCase()
  const contact = contacts.find((entry) => entry.addresses.includes(address)) ?? null
  const imagesTrusted = isTrusted(trusted.state, address)

  async function handleAdd() {
    const startedAt = Date.now()
    try {
      await addContact({ name: person.name, addresses: [address], note: '' })
      contactsChanged()
      notify({ tone: 'neutral', text: 'Added to contacts', startedAt })
    } catch (err) {
      const exists = err instanceof ApiError && err.code === 'contact_exists'
      if (exists) contactsChanged()
      notify({ tone: exists ? 'neutral' : 'danger', text: exists ? 'Already in contacts' : errorText(err), startedAt })
    }
  }

  async function handleCopy() {
    try {
      await navigator.clipboard.writeText(person.email)
      notify({ tone: 'neutral', text: 'Copied' })
    } catch (err) {
      console.warn('Copying the address failed', err)
      notify({ tone: 'danger', text: "Couldn't copy" })
    }
  }

  async function handleImages() {
    const startedAt = Date.now()
    try {
      if (imagesTrusted) await trusted.untrust(address)
      else await trusted.trust(address)
    } catch (err) {
      notify({ tone: 'danger', text: errorText(err), startedAt })
    }
  }

  function handleSearch() {
    navigate(location.pathname + withSearch(location.search, { query: address, scope: 'all_folders' }))
  }

  return (
    <>
      {!own &&
        (contact ? (
          <DropdownMenuItem onClick={() => onEdit(contact)}>
            <UserPenIcon />
            Edit contact
          </DropdownMenuItem>
        ) : (
          <DropdownMenuItem onClick={() => void handleAdd()}>
            <UserPlusIcon />
            Add to contacts
          </DropdownMenuItem>
        ))}
      <DropdownMenuItem onClick={() => void handleCopy()}>
        <CopyIcon />
        Copy address
      </DropdownMenuItem>
      <DropdownMenuItem onClick={handleSearch}>
        <SearchIcon />
        Search mail from them
      </DropdownMenuItem>
      {!own && (
        <>
          <DropdownMenuSeparator />
          <DropdownMenuItem onClick={() => void handleImages()}>
            {imagesTrusted ? <ImageOffIcon /> : <ImageIcon />}
            {imagesTrusted ? 'Stop loading images from them' : 'Always load images from them'}
          </DropdownMenuItem>
        </>
      )}
    </>
  )
}
