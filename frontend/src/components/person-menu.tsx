/**
 * A person in a message's header. A click opens their card: who they are, in full, and what
 * the contacts know. A right-click opens their menu. Both offer the same actions (contacts,
 * their address, a search for it), each through the same action as elsewhere in the app.
 */
import { useId, useState, type ReactElement } from 'react'
import { useLocation, useNavigate } from 'react-router'
import { CopyIcon, PenSquareIcon, SearchIcon, UserPenIcon, UserPlusIcon } from 'lucide-react'
import { ContactDialog, type Editing } from '@/components/contacts-settings-section'
import { Avatar, AvatarFallback } from '@imapio/ui/components/avatar'
import { Button } from '@imapio/ui/components/button'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator } from '@imapio/ui/components/dropdown-menu'
import { UnavailableIf, UnavailableMenuItem } from '@imapio/ui/components/unavailable'
import { Popover, PopoverContent, PopoverTrigger } from '@imapio/ui/components/popover'
import { useOfflineReason } from '@/context/connection-context'
import { useAddContact } from '@/hooks/use-add-contact'
import { useCopyText } from '@imapio/ui/hooks/use-copy-text'
import { contactsChanged, useContacts } from '@/hooks/use-contacts'
import { useSinglePane } from '@/hooks/use-layout-mode'
import { useT } from '@/i18n'
import type { Contact } from '@imapio/api/types'
import { formatInitials } from '@/lib/format-address'
import { mailPath, parseMailRoute, withSearch } from '@/lib/mail-route'

export function PersonMenu({
  person,
  own,
  trigger,
  onWrite,
}: {
  person: { name: string; email: string }
  /** The person's own address: nothing to add or trust. */
  own: boolean
  /** The element that opens the card (a name). */
  trigger: ReactElement
  /** New message: compose to this person. */
  onWrite?: (person: { name: string; email: string }) => void
}) {
  const [editing, setEditing] = useState<Editing>(null)
  // The card is named by the person's name (or address) at its top.
  const nameId = useId()
  // A click opens the person's card under the name; a right-click, their menu at the pointer.
  const [cardOpen, setCardOpen] = useState(false)
  const [point, setPoint] = useState<{ x: number; y: number } | null>(null)
  const edit = (contact: Contact) => {
    setCardOpen(false)
    setEditing({ contact })
  }
  return (
    <>
      <span
        className="contents"
        onContextMenu={(event) => {
          // This person's menu, not the message's around it.
          event.preventDefault()
          event.stopPropagation()
          setCardOpen(false)
          setPoint({ x: event.clientX, y: event.clientY })
        }}
      >
        <Popover open={cardOpen} onOpenChange={setCardOpen}>
          <PopoverTrigger render={trigger} />
          <PopoverContent align="start" aria-labelledby={nameId} className="w-80 p-0">
            <PersonCard nameId={nameId} person={person} own={own} onWrite={onWrite} onEdit={edit} onDone={() => setCardOpen(false)} />
          </PopoverContent>
        </Popover>
        <DropdownMenu
          open={point !== null}
          onOpenChange={(next) => {
            if (!next) setPoint(null)
          }}
        >
          <DropdownMenuContent
            align="start"
            className="w-auto"
            sideOffset={0}
            anchor={point ? { getBoundingClientRect: () => new DOMRect(point.x, point.y, 0, 0) } : undefined}
          >
            <PersonMenuItems person={person} own={own} onWrite={onWrite} onEdit={edit} />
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

/** What the person's card and menu share: their contact, if any, and the actions. */
function usePerson(person: { name: string; email: string }) {
  const contacts = useContacts()
  const add = useAddContact()
  const copy = useCopyText()
  const navigate = useNavigate()
  const location = useLocation()
  const singlePane = useSinglePane()
  const address = person.email.trim().toLowerCase()
  const contact = contacts.find((entry) => entry.addresses.includes(address)) ?? null
  return {
    address,
    contact,
    add: add ? () => void add({ name: person.name, email: address }) : undefined,
    copy: () => void copy(person.email),
    search: () => {
      const query = { query: address, scope: 'all_folders' } as const
      // A phone or tablet shows one pane, and the open message covers the results: drop it so they show.
      // No account ids: an old address that named the account doesn't parse and keeps today's search.
      const route = singlePane ? parseMailRoute(location.pathname, location.search, []) : null
      if (route) navigate(mailPath(route.folder, null, query))
      else navigate(location.pathname + withSearch(location.search, query))
    },
  }
}

/** A click on a name: who it is, in full, with what the contacts know, and the same actions
 * as the menu. Mounted only while open, so contacts load when someone looks. */
function PersonCard({
  nameId,
  person,
  own,
  onWrite,
  onEdit,
  onDone,
}: {
  /** The id the card's name takes, which names the card. */
  nameId: string
  person: { name: string; email: string }
  own: boolean
  onWrite?: (person: { name: string; email: string }) => void
  onEdit: (contact: Contact) => void
  onDone: () => void
}) {
  const t = useT()
  const { address, contact, add, copy, search } = usePerson(person)
  // Compose saves as it goes, and contacts and search are the server's: only Copy works offline.
  const offlineReason = useOfflineReason()
  const name = (contact?.name || person.name).trim()
  const others = contact ? contact.addresses.filter((other) => other !== address) : []
  const note = contact?.note.trim() ?? ''
  const run = (action: () => void) => () => {
    onDone()
    action()
  }
  return (
    <div className="flex flex-col">
      <div className="flex items-start gap-3 p-3">
        <Avatar size="lg" aria-hidden>
          <AvatarFallback className="font-medium">{formatInitials(name || address)}</AvatarFallback>
        </Avatar>
        <div className="flex min-w-0 flex-1 flex-col gap-0.5 text-sm">
          {name && <p id={nameId} dir="auto" className="bidi-start font-medium wrap-break-word text-foreground">{name}</p>}
          {/* Selectable, and broken anywhere: an address is one long word. */}
          <p id={name ? undefined : nameId} dir="auto" className="bidi-start break-all text-muted-foreground select-text">{person.email}</p>
          {others.map((other) => (
            <p key={other} dir="auto" className="bidi-start break-all text-muted-foreground select-text">
              {other}
            </p>
          ))}
          {note && <p dir="auto" className="bidi-start mt-1.5 whitespace-pre-wrap wrap-break-word text-foreground">{note}</p>}
        </div>
      </div>
      <div className="flex flex-col border-t p-1">
        {onWrite && (
          <UnavailableIf reason={offlineReason}>
            <Button variant="ghost" size="sm" className="justify-start" onClick={run(() => onWrite(person))}>
              <PenSquareIcon />
              {t('shell.personMenu.newMessage')}
            </Button>
          </UnavailableIf>
        )}
        {!own &&
          (contact ? (
            <UnavailableIf reason={offlineReason}>
              <Button variant="ghost" size="sm" className="justify-start" onClick={() => onEdit(contact)}>
                <UserPenIcon />
                {t('shell.personMenu.editContact')}
              </Button>
            </UnavailableIf>
          ) : (
            add && (
              <UnavailableIf reason={offlineReason}>
                <Button variant="ghost" size="sm" className="justify-start" onClick={add}>
                  <UserPlusIcon />
                  {t('shell.personMenu.addContact')}
                </Button>
              </UnavailableIf>
            )
          ))}
        <Button variant="ghost" size="sm" className="justify-start" onClick={run(copy)}>
          <CopyIcon />
          {t('shell.personMenu.copyAddress')}
        </Button>
        <UnavailableIf reason={offlineReason}>
          <Button variant="ghost" size="sm" className="justify-start" onClick={run(search)}>
            <SearchIcon />
            {t('shell.personMenu.searchAddress')}
          </Button>
        </UnavailableIf>
      </div>
    </div>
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
  const t = useT()
  const { contact, add, copy, search } = usePerson(person)
  const offlineReason = useOfflineReason()

  /** `label` as a menu item, or shown unavailable while offline. */
  const item = (icon: ReactElement, label: string, onClick: (() => void) | undefined, disabled = false) =>
    offlineReason !== undefined ? (
      <UnavailableMenuItem reason={offlineReason} icon={icon}>
        {label}
      </UnavailableMenuItem>
    ) : (
      <DropdownMenuItem onClick={onClick} disabled={disabled}>
        {icon}
        {label}
      </DropdownMenuItem>
    )

  return (
    <>
      {onWrite && (
        <>
          {item(<PenSquareIcon />, t('shell.personMenu.newMessage'), () => onWrite(person))}
          <DropdownMenuSeparator />
        </>
      )}
      {!own &&
        (contact
          ? item(<UserPenIcon />, t('shell.personMenu.editContact'), () => onEdit(contact))
          : item(<UserPlusIcon />, t('shell.personMenu.addContact'), add, !add))}
      <DropdownMenuItem onClick={copy}>
        <CopyIcon />
        {t('shell.personMenu.copyAddress')}
      </DropdownMenuItem>
      {item(<SearchIcon />, t('shell.personMenu.searchAddress'), search)}
    </>
  )
}
