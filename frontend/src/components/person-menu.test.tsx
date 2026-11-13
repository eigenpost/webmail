import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { MemoryRouter, Route, Routes, useLocation } from 'react-router'
import { describe, expect, it, vi } from 'vitest'
import { PersonMenu } from '@/components/person-menu'
import { NotifyContext } from '@/context/notify-context'

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return {
    ...actual,
    addContact: vi.fn().mockResolvedValue({ id: '9', name: 'Alice', addresses: ['alice@example.org'], note: '' }),
    listContacts: vi
      .fn()
      .mockResolvedValue([{ id: '1', name: 'Bob Example', addresses: ['bob@example.net', 'bob@work.example.net'], note: 'Plays bass' }]),
  }
})
import { addContact } from '@/lib/api'

function Search() {
  return <output>{useLocation().search}</output>
}

/** Renders the person's name and returns it, the trigger for both the card and the menu. */
function renderPerson(person: { name: string; email: string }, own = false) {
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
  return screen.getByRole('button', { name: person.name })
}

async function openCard(person: { name: string; email: string }, own = false) {
  fireEvent.click(renderPerson(person, own))
  return within(await screen.findByRole('dialog'))
}

describe('PersonMenu', () => {
  it('opens the card on a click, with the name and address in full', async () => {
    const card = await openCard({ name: 'Alice', email: 'Alice@Example.org' })
    expect(card.getByText('Alice')).toBeInTheDocument()
    expect(card.getByText('Alice@Example.org')).toBeInTheDocument()
    expect(screen.queryByRole('menu')).not.toBeInTheDocument()
  })

  it("shows what the contacts know: the contact's name, other addresses and note", async () => {
    const card = await openCard({ name: 'Bob', email: 'bob@example.net' })
    expect(await card.findByText('Bob Example')).toBeInTheDocument()
    expect(card.getByText('bob@work.example.net')).toBeInTheDocument()
    expect(card.getByText('Plays bass')).toBeInTheDocument()
    expect(card.getByRole('button', { name: 'Edit contact…' })).toBeInTheDocument()
  })

  it('adds a stranger to contacts from the card', async () => {
    const card = await openCard({ name: 'Alice', email: 'Alice@Example.org' })
    fireEvent.click(card.getByRole('button', { name: 'Add to contacts' }))
    await waitFor(() =>
      expect(addContact).toHaveBeenCalledWith({ name: 'Alice', addresses: ['alice@example.org'], note: '' }),
    )
  })

  it('searches every folder for the address and closes the card', async () => {
    const card = await openCard({ name: 'Alice', email: 'alice@example.org' })
    fireEvent.click(card.getByRole('button', { name: 'Search this address' }))
    expect(screen.getByRole('status')).toHaveTextContent('?q=alice%40example.org&scope=all')
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
  })

  it('leaves out contacts for the person themselves', async () => {
    const card = await openCard({ name: 'Me', email: 'me@example.com' }, true)
    expect(card.getByRole('button', { name: 'Copy address' })).toBeInTheDocument()
    expect(card.queryByRole('button', { name: 'Add to contacts' })).not.toBeInTheDocument()
  })

  it('opens the menu on a right-click, not the card', async () => {
    fireEvent.contextMenu(renderPerson({ name: 'Bob', email: 'bob@example.net' }))
    expect(await screen.findByRole('menuitem', { name: 'Edit contact…' })).toBeInTheDocument()
    expect(screen.getByRole('menuitem', { name: 'Search this address' })).toBeInTheDocument()
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  })
})
