import { describe, expect, it, vi } from 'vitest'
import { fireEvent, render, screen } from '@testing-library/react'
import { ContactsPicker } from '@/components/compose/contacts-picker'

const contacts = [
  { id: '1', name: 'Alice Doe', addresses: ['alice@example.org'], note: '' },
  { id: '2', name: 'Bob', addresses: ['bob@example.net'], note: '' },
]

function open(chosen: Set<string> = new Set(), onAdd = vi.fn()) {
  render(<ContactsPicker field="To" contacts={contacts} chosen={chosen} onAdd={onAdd} />)
  fireEvent.click(screen.getByRole('button', { name: 'Add from contacts to To' }))
  return onAdd
}

describe('ContactsPicker', () => {
  it('adds the ticked contacts', async () => {
    const onAdd = open()
    fireEvent.click(await screen.findByRole('checkbox', { name: /Alice Doe/ }))
    fireEvent.click(screen.getByRole('checkbox', { name: /Bob/ }))
    fireEvent.click(screen.getByRole('button', { name: 'Add 2' }))
    expect(onAdd).toHaveBeenCalledWith([
      { name: 'Alice Doe', email: 'alice@example.org' },
      { name: 'Bob', email: 'bob@example.net' },
    ])
  })

  it('shows people already in the field as ticked and never adds them again', async () => {
    const onAdd = open(new Set(['alice@example.org']))
    const alice = await screen.findByRole('checkbox', { name: /Alice Doe/ })
    expect(alice).toHaveAttribute('aria-checked', 'true')
    fireEvent.click(alice)
    expect(screen.getByRole('button', { name: 'Add' })).toBeDisabled()
    expect(onAdd).not.toHaveBeenCalled()
  })

  it('filters by name or address', async () => {
    open()
    fireEvent.change(await screen.findByRole('searchbox', { name: 'Search contacts' }), { target: { value: 'bob' } })
    expect(screen.queryByRole('checkbox', { name: /Alice Doe/ })).not.toBeInTheDocument()
    expect(screen.getByRole('checkbox', { name: /Bob/ })).toBeInTheDocument()
  })
})
