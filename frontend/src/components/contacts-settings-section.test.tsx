/** Settings → Contacts: where the add button sits, with and without contacts. */
import { screen } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { Contact } from '@eigenpost/api/types'
import { ContactsSettingsSection } from '@/components/contacts-settings-section'
import { getContactsSource, listContacts } from '@/lib/api'
import { renderSettings } from '@/test-utils/settings'

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return { ...actual, getContactsSource: vi.fn(), listContacts: vi.fn() }
})

const BOB: Contact = { id: 'c1', name: 'Bob', addresses: ['bob@example.com'], note: '' }

beforeEach(() => {
  vi.mocked(getContactsSource).mockReset().mockResolvedValue({ kind: 'server', available: true })
  vi.mocked(listContacts).mockReset()
})

describe('ContactsSettingsSection', () => {
  it('with no contacts, says so and offers the one add button inside the empty list', async () => {
    vi.mocked(listContacts).mockResolvedValue([])
    renderSettings(<ContactsSettingsSection />)

    const empty = await screen.findByText('No contacts yet.')
    const add = screen.getAllByRole('button', { name: 'Add contact…' })
    expect(add).toHaveLength(1)
    expect(empty.parentElement).toContainElement(add[0])
    expect(add[0].closest('header')).toBeNull()
  })

  it('with contacts, puts the add button beside the title and shows no empty text', async () => {
    vi.mocked(listContacts).mockResolvedValue([BOB])
    renderSettings(<ContactsSettingsSection />)

    await screen.findByText('Bob')
    const add = screen.getAllByRole('button', { name: 'Add contact…' })
    expect(add).toHaveLength(1)
    expect(add[0].closest('header')).not.toBeNull()
    expect(screen.queryByText('No contacts yet.')).not.toBeInTheDocument()
  })
})
