/**
 * The person's contacts, for suggestions and the trust rule: fetched once per page and
 * refreshed after any change made here.
 */
import { useEffect, useState } from 'react'
import { useOffline } from '@/context/connection-context'
import { listContacts } from '@/lib/api'
import type { Contact, Correspondent } from '@eigenpost/api/types'

let request: Promise<Contact[]> | null = null
const listeners = new Set<() => void>()

function load(): Promise<Contact[]> {
  request ??= listContacts().catch((err: unknown) => {
    // No contacts in suggestions; the address book page shows why.
    console.warn('contacts: not loaded', err)
    request = null
    return []
  })
  return request
}

/** Drops the cached list after a change, so every user of it loads again. */
export function contactsChanged() {
  request = null
  listeners.forEach((listener) => listener())
}

/** The person's contacts; empty until loaded, when they can't be, and while `enabled` is false. */
export function useContacts(enabled = true): Contact[] {
  const [list, setList] = useState<Contact[]>([])
  const [version, setVersion] = useState(0)
  useEffect(() => {
    const listener = () => setVersion((v) => v + 1)
    listeners.add(listener)
    return () => {
      listeners.delete(listener)
    }
  }, [])
  // Offline there's nothing to ask; a list that failed loads again once the connection is back.
  const offline = useOffline()
  useEffect(() => {
    if (!enabled || offline) return
    let current = true
    void load().then((loaded) => {
      if (current) setList(loaded)
    })
    return () => {
      current = false
    }
  }, [version, enabled, offline])
  return enabled ? list : []
}

/** Contacts first, then correspondents, one entry per address; a contact's name wins. */
export function withContactsFirst(contacts: Contact[], correspondents: Correspondent[]): Correspondent[] {
  const seen = new Set<string>()
  const out: Correspondent[] = []
  for (const contact of contacts) {
    for (const address of contact.addresses) {
      if (seen.has(address)) continue
      seen.add(address)
      out.push({ name: contact.name, address, sent: 0, received: 0 })
    }
  }
  for (const person of correspondents) {
    const address = person.address.toLowerCase()
    if (!seen.has(address)) {
      seen.add(address)
      out.push(person)
    }
  }
  return out
}
