/** Settings → Writing: the compose format and the person's signatures. */
import { fireEvent, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import { WritingSettingsSection } from '@/components/writing-settings-section'
import type { AccountListItem, Signature } from '@eigenpost/api/types'
import { useAccounts } from '@/hooks/use-accounts'
import { renderWithPreferences } from '@/test-utils/settings'

vi.mock('@/hooks/use-accounts', () => ({ useAccounts: vi.fn() }))
vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return {
    ...actual,
    listSignatures: vi.fn(),
    createSignature: vi.fn(),
    updateSignature: vi.fn(),
    deleteSignature: vi.fn(),
  }
})

import { ApiError, createSignature, deleteSignature, listSignatures, updateSignature } from '@/lib/api'

// jsdom lays nothing out; ProseMirror measures a Range to scroll the cursor into view.
function emptyRects(): DOMRectList {
  const list: DOMRect[] = []
  return Object.assign(list, { item: (index: number) => list[index] ?? null }) as unknown as DOMRectList
}
if (typeof Range.prototype.getClientRects !== 'function') {
  Range.prototype.getClientRects = emptyRects
  Range.prototype.getBoundingClientRect = () => new DOMRect()
}

const FULL: Signature = { id: 's-full', name: 'Full', html: '<p>Alice Example</p>', updatedAt: '2026-10-27T10:00:00Z' }
const ALICE: AccountListItem = { id: 'acct-1', imapUsername: 'alice', address: 'alice@example.com', isPrimary: true, credentialStatus: 'ok' }
const BOB: AccountListItem = { id: 'acct-2', imapUsername: 'bob', address: 'bob@example.org', isPrimary: false, credentialStatus: 'ok' }

function renderSection() {
  return renderWithPreferences(<WritingSettingsSection />)
}

// Each signature's editor is a lazy chunk; loading it the first time can take seconds while other
// suites compete for the CPU. Loaded here, before any test renders, the lazy import finds it ready, and
// a chunk that fails to load fails this hook instead of looking like a missing textbox.
beforeAll(async () => {
  await import('@/components/compose/rich-editor')
})

beforeEach(() => {
  vi.mocked(useAccounts).mockReturnValue({ data: [ALICE, BOB], error: null, loading: false, refetch: vi.fn() })
  vi.mocked(listSignatures).mockReset().mockResolvedValue([FULL])
  vi.mocked(createSignature).mockReset()
  vi.mocked(updateSignature).mockReset()
  vi.mocked(deleteSignature).mockReset()
})

describe('WritingSettingsSection', () => {
  it('sets the compose format', async () => {
    const value = renderSection()
    const format = within(screen.getByRole('group', { name: 'Compose format' }))
    expect(format.getByRole('button', { name: 'Formatted' })).toHaveAttribute('aria-pressed', 'true')

    fireEvent.click(format.getByRole('button', { name: 'Plain text' }))
    expect(value.setPreference).toHaveBeenCalledWith('composeFormat', 'plain')
    await screen.findByLabelText('Name')
  })

  it("links each account's default signatures, on the account's page", async () => {
    renderSection()
    await screen.findByLabelText('Name')

    expect(screen.getByRole('link', { name: 'alice@example.com' })).toHaveAttribute('href', '/settings/accounts/acct-1#setting-signature')
    expect(screen.getByRole('link', { name: 'bob@example.org' })).toHaveAttribute('href', '/settings/accounts/acct-2#setting-signature')
  })

  it('with no signatures, says so with New signature inside the empty list, and none beside the heading', async () => {
    vi.mocked(listSignatures).mockResolvedValue([])
    renderSection()

    const empty = await screen.findByText('No signatures yet.')
    const buttons = screen.getAllByRole('button', { name: 'New signature' })
    expect(buttons).toHaveLength(1)
    expect(empty.parentElement).toContainElement(buttons[0])
  })

  it('lists each signature in its own editor', async () => {
    renderSection()

    expect(await screen.findByLabelText('Name')).toHaveValue('Full')
    expect(await screen.findByRole('textbox', { name: 'Signature Full' })).toHaveTextContent('Alice Example')
    // Nothing changed yet.
    expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled()
    expect(screen.queryByText('No signatures yet.')).not.toBeInTheDocument()
  })

  it('New signature creates one with Save, then reloads the list', async () => {
    const user = userEvent.setup()
    vi.mocked(createSignature).mockResolvedValue({ id: 's-short', name: 'Short', html: '', updatedAt: '2026-10-27T10:00:00Z' })
    renderSection()
    await screen.findByLabelText('Name')

    await user.click(screen.getByRole('button', { name: 'New signature' }))
    const names = screen.getAllByLabelText('Name')
    await user.type(names[names.length - 1], '  Short ')
    const saves = screen.getAllByRole('button', { name: 'Save' })
    await user.click(saves[saves.length - 1])

    await waitFor(() => expect(createSignature).toHaveBeenCalledWith({ name: 'Short', html: '' }))
    await waitFor(() => expect(listSignatures).toHaveBeenCalledTimes(2))
  })

  it('a new signature needs a name', async () => {
    const user = userEvent.setup()
    renderSection()
    await screen.findByLabelText('Name')

    await user.click(screen.getByRole('button', { name: 'New signature' }))

    const saves = screen.getAllByRole('button', { name: 'Save' })
    expect(saves[saves.length - 1]).toBeDisabled()
  })

  it('Save updates a renamed signature', async () => {
    const user = userEvent.setup()
    vi.mocked(updateSignature).mockResolvedValue({ ...FULL, name: 'Long' })
    renderSection()
    const name = await screen.findByLabelText('Name')

    await user.clear(name)
    await user.type(name, 'Long')
    await user.click(screen.getByRole('button', { name: 'Save' }))

    await waitFor(() => expect(updateSignature).toHaveBeenCalledWith('s-full', { name: 'Long', html: '<p>Alice Example</p>' }))
  })

  it('a 400 from the server shows "Signature is too long"', async () => {
    const user = userEvent.setup()
    vi.mocked(updateSignature).mockRejectedValue(new ApiError({ status: 400, code: 'invalid_request', message: 'html too long' }))
    renderSection()
    const name = await screen.findByLabelText('Name')

    await user.type(name, '!')
    await user.click(screen.getByRole('button', { name: 'Save' }))

    expect(await screen.findByRole('alert')).toHaveTextContent('Signature is too long')
  })

  describe('Delete', () => {
    beforeEach(() => {
      vi.useFakeTimers({ shouldAdvanceTime: true })
    })
    afterEach(() => {
      vi.useRealTimers()
    })

    it('hides it at once and deletes it once its Undo has passed, then reloads the list', async () => {
      const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime })
      vi.mocked(deleteSignature).mockResolvedValue(undefined)
      renderSection()
      await screen.findByLabelText('Name')

      await user.click(screen.getByRole('button', { name: 'Delete' }))

      expect(screen.queryByLabelText('Name')).not.toBeInTheDocument()
      expect(await screen.findByText('Signature deleted')).toBeInTheDocument()
      expect(deleteSignature).not.toHaveBeenCalled()

      await vi.advanceTimersByTimeAsync(5000)

      await waitFor(() => expect(deleteSignature).toHaveBeenCalledWith('s-full'))
      await waitFor(() => expect(listSignatures).toHaveBeenCalledTimes(2))
    })

    it('Undo brings it back and nothing is deleted', async () => {
      const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime })
      renderSection()
      await screen.findByLabelText('Name')

      await user.click(screen.getByRole('button', { name: 'Delete' }))
      await user.click(await screen.findByRole('button', { name: /Undo/ }))
      await vi.advanceTimersByTimeAsync(5000)

      expect(screen.getByLabelText('Name')).toHaveValue('Full')
      expect(deleteSignature).not.toHaveBeenCalled()
    })
  })

  it('Delete on an unsaved new signature only drops it', async () => {
    const user = userEvent.setup()
    renderSection()
    await screen.findByLabelText('Name')

    await user.click(screen.getByRole('button', { name: 'New signature' }))
    const deletes = screen.getAllByRole('button', { name: 'Delete' })
    await user.click(deletes[deletes.length - 1])

    expect(screen.getAllByLabelText('Name')).toHaveLength(1)
    expect(deleteSignature).not.toHaveBeenCalled()
  })
})
