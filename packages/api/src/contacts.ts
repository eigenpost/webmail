// The address book.
import type { Contact, ContactInput, ContactsSource } from './types'
import { compareText } from '@eigenpost/i18n/locale-text'
import { DEFAULT_BASE_URL, authorizedFetch, throwApiError } from './core'

/** GET /api/v1/contacts/source */
export async function getContactsSource(baseUrl: string = DEFAULT_BASE_URL): Promise<ContactsSource> {
  const response = await authorizedFetch(`${baseUrl}/api/v1/contacts/source`, {}, baseUrl)
  if (!response.ok) await throwApiError(response)
  return (await response.json()) as ContactsSource
}

/** GET /api/v1/contacts, all of them, sorted by name in the active language (the server's order
 * doesn't know it), then by first address. */
export async function listContacts(baseUrl: string = DEFAULT_BASE_URL): Promise<Contact[]> {
  const response = await authorizedFetch(`${baseUrl}/api/v1/contacts`, {}, baseUrl)
  if (!response.ok) await throwApiError(response)
  const { contacts } = (await response.json()) as { contacts: Contact[] }
  return contacts.toSorted(
    (a, b) => compareText(a.name, b.name) || compareText(a.addresses[0] ?? '', b.addresses[0] ?? ''),
  )
}

/** POST /api/v1/contacts; an address already saved is `ApiError` 409 `contact_exists`. */
export async function addContact(input: ContactInput, baseUrl: string = DEFAULT_BASE_URL): Promise<Contact> {
  const response = await authorizedFetch(
    `${baseUrl}/api/v1/contacts`,
    { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(input) },
    baseUrl,
  )
  if (!response.ok) await throwApiError(response)
  return (await response.json()) as Contact
}

/** PUT /api/v1/contacts/{id} */
export async function updateContact(id: string, input: ContactInput, baseUrl: string = DEFAULT_BASE_URL): Promise<Contact> {
  const response = await authorizedFetch(
    `${baseUrl}/api/v1/contacts/${encodeURIComponent(id)}`,
    { method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(input) },
    baseUrl,
  )
  if (!response.ok) await throwApiError(response)
  return (await response.json()) as Contact
}

/** DELETE /api/v1/contacts/{id} */
export async function deleteContact(id: string, baseUrl: string = DEFAULT_BASE_URL): Promise<void> {
  const response = await authorizedFetch(
    `${baseUrl}/api/v1/contacts/${encodeURIComponent(id)}`,
    { method: 'DELETE' },
    baseUrl,
  )
  if (!response.ok) await throwApiError(response)
}

/** POST /api/v1/contacts/import with a vCard file. */
export async function importContacts(file: Blob, baseUrl: string = DEFAULT_BASE_URL): Promise<{ added: number; skipped: number }> {
  const response = await authorizedFetch(
    `${baseUrl}/api/v1/contacts/import`,
    { method: 'POST', headers: { 'Content-Type': 'text/vcard' }, body: file },
    baseUrl,
  )
  if (!response.ok) await throwApiError(response)
  return (await response.json()) as { added: number; skipped: number }
}

/** GET /api/v1/contacts/export, as a file to save. */
export async function exportContacts(baseUrl: string = DEFAULT_BASE_URL): Promise<Blob> {
  const response = await authorizedFetch(`${baseUrl}/api/v1/contacts/export`, {}, baseUrl)
  if (!response.ok) await throwApiError(response)
  return response.blob()
}
