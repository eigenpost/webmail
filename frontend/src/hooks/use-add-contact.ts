/** "Add to contacts" for one address, with its notices: the person menu and compose chips. */
import { useContext } from 'react'
import { NotifyContext } from '@eigenpost/ui/lib/notify'
import { contactsChanged } from '@/hooks/use-contacts'
import { ApiError, addContact } from '@/lib/api'
import { t } from '@/i18n'

/** `null` outside the app's notice slot (a component rendered on its own). */
export function useAddContact(): ((person: { name: string; email: string }) => Promise<void>) | null {
  const notify = useContext(NotifyContext)
  if (notify === null) return null
  return async (person) => {
    const startedAt = Date.now()
    try {
      await addContact({ name: person.name, addresses: [person.email.trim().toLowerCase()], note: '' })
      contactsChanged()
      notify({ tone: 'neutral', text: t('shell.addContact.added'), startedAt })
    } catch (err) {
      const exists = err instanceof ApiError && err.code === 'contact_exists'
      if (exists) contactsChanged()
      notify({
        tone: exists ? 'neutral' : 'danger',
        text: exists
          ? t('shell.addContact.exists')
          : err instanceof ApiError && err.message
            ? err.message
            : t('shell.addContact.failed'),
        startedAt,
      })
    }
  }
}
