/** "Add to contacts" for a message's sender (specs/028): says so if the address is already there. */
import { useState } from 'react'
import { UserPlusIcon } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { useNotify } from '@/context/notify-context'
import { contactsChanged, useContacts } from '@/hooks/use-contacts'
import { ApiError, addContact } from '@/lib/api'
import { cn } from '@/lib/utils'

export function AddToContacts({ sender, className }: { sender: { name: string; email: string }; className?: string }) {
  const contacts = useContacts()
  const notify = useNotify()
  const [pending, setPending] = useState(false)
  const address = sender.email.trim().toLowerCase()
  if (contacts.some((contact) => contact.addresses.includes(address))) return null

  async function handleAdd() {
    const startedAt = Date.now()
    setPending(true)
    try {
      await addContact({ name: sender.name, addresses: [address], note: '' })
      contactsChanged()
      notify({ tone: 'neutral', text: 'Added to contacts', startedAt })
    } catch (err) {
      const exists = err instanceof ApiError && err.code === 'contact_exists'
      if (exists) contactsChanged()
      notify({
        tone: exists ? 'neutral' : 'danger',
        text: exists ? 'Already in contacts' : err instanceof ApiError && err.message ? err.message : 'Something went wrong',
        startedAt,
      })
    } finally {
      setPending(false)
    }
  }

  return (
    <Button
      type="button"
      variant="ghost"
      size="xs"
      disabled={pending}
      className={cn('self-start text-muted-foreground', className)}
      onClick={() => void handleAdd()}
    >
      <UserPlusIcon />
      Add to contacts
    </Button>
  )
}
