import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'
import { AddressField } from '@/components/compose/address-field'
import { suggest } from '@/hooks/use-correspondents'
import type { Correspondent } from '@eigenpost/api/types'

// Ten people whose names start with "Bo", in the server's order (sent, then received).
const PEOPLE: Correspondent[] = Array.from({ length: 10 }, (_, i) => ({
  name: `Bob ${i}`,
  address: `bob${i}@example.org`,
  sent: 10 - i,
  received: 0,
}))

function setup(defaultValue = '', correspondents = PEOPLE) {
  const onChange = vi.fn()
  render(
    <>
      <label htmlFor="to">To</label>
      <AddressField id="to" defaultValue={defaultValue} onChange={onChange} correspondents={correspondents} />
    </>,
  )
  return { onChange, input: screen.getByLabelText('To'), user: userEvent.setup() }
}

const chips = () => screen.queryAllByRole('button', { name: /^Remove / }).map((button) => button.getAttribute('aria-label'))

describe('AddressField', () => {
  it('puts a chip back into the field as text from its menu’s Edit address', async () => {
    const { input } = setup('Bob <bob@example.org>, carol@example.net')
    fireEvent.contextMenu(screen.getByText('Bob'))
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Edit address' }))
    expect(chips()).toEqual(['Remove carol@example.net'])
    expect(input).toHaveValue('Bob <bob@example.org>')
  })

  it('starts with a chip per address in its default value', () => {
    setup('Bob <bob@example.org>, carol@example.net')
    expect(chips()).toEqual(['Remove bob@example.org', 'Remove carol@example.net'])
  })

  it('suggests nothing for one character', async () => {
    const { input, user } = setup()
    await user.type(input, 'b')
    expect(screen.queryByRole('listbox')).not.toBeInTheDocument()
  })

  it('suggests at most 8 people from two characters', async () => {
    const { input, user } = setup()
    await user.type(input, 'bo')
    const listbox = await screen.findByRole('listbox')
    expect(within(listbox).getAllByRole('option')).toHaveLength(8)
    expect(within(listbox).getAllByRole('option')[0]).toHaveTextContent('Bob 0')
  })

  it('↓ then Enter picks the highlighted person as a chip', async () => {
    const { input, user, onChange } = setup()
    await user.type(input, 'bo')
    await screen.findByRole('listbox')

    await user.keyboard('{ArrowDown}{Enter}')

    await waitFor(() => expect(chips()).toEqual(['Remove bob1@example.org']))
    expect(input).toHaveValue('')
    expect(onChange).toHaveBeenLastCalledWith('Bob 1 <bob1@example.org>')
    expect(screen.queryByRole('listbox')).not.toBeInTheDocument()
  })

  it('Enter on a typed address makes it a chip', async () => {
    const { input, user, onChange } = setup('', [])
    await user.type(input, 'carol@example.net{Enter}')
    expect(chips()).toEqual(['Remove carol@example.net'])
    expect(onChange).toHaveBeenLastCalledWith('carol@example.net')
  })

  it('a comma or semicolon ends an address', async () => {
    const { input, user, onChange } = setup('', [])
    await user.type(input, 'carol@example.net;dave@example.net,')
    expect(chips()).toEqual(['Remove carol@example.net', 'Remove dave@example.net'])
    expect(onChange).toHaveBeenLastCalledWith('carol@example.net, dave@example.net')
  })

  it('pasted addresses become chips', async () => {
    const { input, user } = setup('', [])
    await user.click(input)
    await user.paste('carol@example.net, Dave <dave@example.net>')
    expect(chips()).toEqual(['Remove carol@example.net', 'Remove dave@example.net'])
  })

  it('Backspace in the empty field removes the last chip', async () => {
    const { input, user, onChange } = setup('bob@example.org, carol@example.net')
    await user.click(input)
    await user.keyboard('{Backspace}')
    expect(chips()).toEqual(['Remove bob@example.org'])
    expect(onChange).toHaveBeenLastCalledWith('bob@example.org')
  })

  it('reports text not yet a chip after the chips', async () => {
    const { input, user, onChange } = setup('bob@example.org', [])
    await user.type(input, 'car')
    expect(onChange).toHaveBeenLastCalledWith('bob@example.org, car')
  })

  it('leaves out people already chosen', async () => {
    const { input, user } = setup('bob0@example.org')
    await user.type(input, 'bo')
    const options = within(await screen.findByRole('listbox')).getAllByRole('option')
    expect(options[0]).toHaveTextContent('Bob 1')
  })
})

describe('suggest', () => {
  const list: Correspondent[] = [
    { name: 'Bob Stone', address: 'bob@example.org', sent: 3, received: 1 },
    { name: '', address: 'carol.jones@example.net', sent: 0, received: 2 },
    { name: 'Robert', address: 'rob@example.com', sent: 0, received: 1 },
  ]

  it.each([
    ['b', []],
    ['bo', ['bob@example.org']],
    ['st', ['bob@example.org']],
    ['jo', ['carol.jones@example.net']],
    ['ob', []],
    ['  RO ', ['rob@example.com']],
  ])('%j', (query, addresses) => {
    expect(suggest(list, query, new Set()).map((person) => person.address)).toEqual(addresses)
  })

  it('stops at the limit', () => {
    expect(suggest(PEOPLE, 'bo', new Set())).toHaveLength(8)
  })
})
