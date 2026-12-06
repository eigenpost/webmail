/** Signing keys: the signing key first, the spare's state on its row, and Rotate held until the spare is published. */
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { listDkimKeys, listDomains, removeDkimKey, rotateDkim } from '@eigenpost/api'
import type { DkimKey } from '@eigenpost/api/types'
import { domain, renderPage } from '@/test-render'
import { formatDay } from '@/format'
import { DkimSection } from '@/sections/dkim-section'

vi.mock('@eigenpost/api', () => import('@/test-api').then((m) => m.mockedApi()))

function key(selector: string, rest: Partial<DkimKey> = {}): DkimKey {
  return { selector, signing: false, record: '', published: true, removeAt: null, ...rest }
}

const SIGNING = key('2026a', { signing: true })
const SPARE_RECORD = '2026b._domainkey.example.org. TXT "v=DKIM1; k=ed25519; p=c3BhcmU="'

// Menus and dialogs animate in; jsdom never ends the animation's pointer-events: none.
const setup = () => userEvent.setup({ pointerEventsCheck: 0 })

function renderKeys() {
  return renderPage(<DkimSection />, '/domains/example.org/dkim', { route: '/domains/:domain/dkim' })
}

function badge(text: string) {
  return screen.getByText(text).closest('[data-slot="status-badge"]')
}

beforeEach(() => {
  vi.clearAllMocks()
  localStorage.clear()
  vi.mocked(listDomains).mockResolvedValue([domain('example.org')])
})

describe('Signing keys', () => {
  it('lists the signing key first, then the spare, then the one being removed, each with its state', async () => {
    const removeAt = '2026-12-11T10:00:00Z'
    vi.mocked(listDkimKeys).mockResolvedValue([key('2025z', { removeAt }), key('2026b'), SIGNING])
    renderKeys()
    const list = await screen.findByRole('list', { name: 'Signing keys' })
    const rows = within(list).getAllByRole('listitem')
    expect(rows.map((row) => within(row).getByText(/^20\d\d[a-z]$/).textContent)).toEqual(['2026a', '2026b', '2025z'])
    expect(listDkimKeys).toHaveBeenCalledWith('example.org')
    expect(badge('Signing')).not.toBeNull()
    expect(badge('Spare')).not.toBeNull()
    expect(badge(`Removal on ${formatDay(removeAt)}`)).not.toBeNull()
  })

  it('rotates after asking, and says so', async () => {
    const user = setup()
    vi.mocked(listDkimKeys).mockResolvedValue([SIGNING, key('2026b')])
    vi.mocked(rotateDkim).mockResolvedValue([key('2026a', { removeAt: '2026-12-11T10:00:00Z' }), key('2026b', { signing: true })])
    renderKeys()
    await user.click(await screen.findByRole('button', { name: 'Rotate' }))
    const dialog = await screen.findByRole('alertdialog', { name: 'Rotate signing key?' })
    expect(rotateDkim).not.toHaveBeenCalled()
    await user.click(within(dialog).getByRole('button', { name: 'Rotate' }))
    await waitFor(() => expect(rotateDkim).toHaveBeenCalledWith('example.org'))
    expect(await screen.findByText('Signing key rotated')).toBeInTheDocument()
  })

  it('holds Rotate until the spare’s record is published, showing the record on the spare', async () => {
    const user = setup()
    vi.mocked(listDkimKeys).mockResolvedValue([SIGNING, key('2026b', { published: false, record: SPARE_RECORD })])
    renderKeys()
    const rotate = await screen.findByRole('button', { name: 'Rotate' })
    expect(rotate).toHaveAttribute('aria-disabled', 'true')
    expect(rotate).toHaveAccessibleDescription("Publish the spare's record first")
    await user.click(rotate)
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
    expect(rotateDkim).not.toHaveBeenCalled()

    const spareRow = within(screen.getByRole('list', { name: 'Signing keys' }))
      .getAllByRole('listitem')
      .find((row) => within(row).queryByText('Spare') !== null)
    expect(spareRow).toBeDefined()
    expect(within(spareRow!).getByText('2026b._domainkey.example.org')).toBeInTheDocument()
    expect(within(spareRow!).getByText('v=DKIM1; k=ed25519; p=c3BhcmU=')).toBeInTheDocument()
  })

  it('offers Add spare when the domain has one key', async () => {
    const user = setup()
    vi.mocked(listDkimKeys).mockResolvedValue([SIGNING])
    vi.mocked(rotateDkim).mockResolvedValue([SIGNING, key('2026b', { published: false })])
    renderKeys()
    expect(screen.queryByRole('button', { name: 'Rotate' })).not.toBeInTheDocument()
    await user.click(await screen.findByRole('button', { name: 'Add spare' }))
    await waitFor(() => expect(rotateDkim).toHaveBeenCalledWith('example.org'))
    // No confirm for adding a spare: nothing stops signing.
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
    expect(await screen.findByText('Spare')).toBeInTheDocument()
  })

  it('never removes the signing key; another key is removed after asking', async () => {
    const user = setup()
    vi.mocked(listDkimKeys).mockResolvedValue([SIGNING, key('2026b')])
    vi.mocked(removeDkimKey).mockResolvedValue(undefined)
    renderKeys()
    await user.click(await screen.findByRole('button', { name: 'Actions for 2026a' }))
    const held = await screen.findByRole('menuitem', { name: /Remove…/ })
    expect(held).toHaveAttribute('aria-disabled', 'true')
    expect(held).toHaveTextContent('Signing with this key')
    await user.keyboard('{Escape}')

    await user.click(screen.getByRole('button', { name: 'Actions for 2026b' }))
    await user.click(await screen.findByRole('menuitem', { name: 'Remove…' }))
    const dialog = await screen.findByRole('alertdialog', { name: 'Remove key 2026b?' })
    await user.click(within(dialog).getByRole('button', { name: 'Remove' }))
    await waitFor(() => expect(removeDkimKey).toHaveBeenCalledWith('example.org', '2026b'))
  })
})
