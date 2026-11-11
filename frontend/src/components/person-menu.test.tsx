import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { MemoryRouter, Route, Routes, useLocation } from 'react-router'
import { describe, expect, it, vi } from 'vitest'
import { PersonMenu } from '@/components/person-menu'
import { NotifyContext } from '@/context/notify-context'

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return {
    ...actual,
    addContact: vi.fn().mockResolvedValue({ id: '9', name: 'Alice', addresses: ['alice@example.org'], note: '' }),
    listContacts: vi.fn().mockResolvedValue([{ id: '1', name: 'Bob', addresses: ['bob@example.net'], note: '' }]),
  }
})
import { addContact } from '@/lib/api'

function Search() {
  return <output>{useLocation().search}</output>
}

function open(person: { name: string; email: string }, own = false) {
  render(
    <MemoryRouter initialEntries={['/mail/a/INBOX/7']}>
      <NotifyContext.Provider value={() => () => undefined}>
          <Routes>
            <Route
              path="*"
              element={
                <>
                  <PersonMenu person={person} own={own} trigger={<button type="button">{person.name}</button>} />
                  <Search />
                </>
              }
            />
          </Routes>
      </NotifyContext.Provider>
    </MemoryRouter>,
  )
  fireEvent.click(screen.getByRole('button', { name: person.name }))
}

describe('PersonMenu', () => {
  it('adds a stranger to contacts', async () => {
    open({ name: 'Alice', email: 'Alice@Example.org' })
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Add to contacts' }))
    await waitFor(() =>
      expect(addContact).toHaveBeenCalledWith({ name: 'Alice', addresses: ['alice@example.org'], note: '' }),
    )
  })

  it('offers Edit contact… for a contact', async () => {
    open({ name: 'Bob', email: 'bob@example.net' })
    expect(await screen.findByRole('menuitem', { name: 'Edit contact…' })).toBeInTheDocument()
  })

  it('searches every folder for the address', async () => {
    open({ name: 'Alice', email: 'alice@example.org' })
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Search this address' }))
    expect(screen.getByRole('status')).toHaveTextContent('?q=alice%40example.org&scope=all')
  })

  it('leaves out contacts for the person themselves', async () => {
    open({ name: 'Me', email: 'me@example.com' }, true)
    expect(await screen.findByRole('menuitem', { name: 'Copy address' })).toBeInTheDocument()
    expect(screen.queryByRole('menuitem', { name: 'Add to contacts' })).not.toBeInTheDocument()
  })
})
