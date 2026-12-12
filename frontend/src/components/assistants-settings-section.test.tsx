import { render as rtlRender, renderHook, screen, fireEvent, waitFor, within, type RenderOptions } from '@testing-library/react'
import type { ReactElement } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { AssistantsSettingsSection } from '@/components/assistants-settings-section'
import { NotifyProvider } from '@eigenpost/ui/components/notice-host'
import { AppConnectionContext } from '@/context/connection-context'
import { useAssistants } from '@/hooks/use-assistants'
import { ApiError } from '@/lib/api'
import type { AccountListItem, AssistantActivityEntry, AssistantConnection } from '@eigenpost/api/types'
import type { UseAccountsResult } from '@/hooks/use-accounts'

vi.mock('@/hooks/use-accounts', () => ({
  useAccounts: vi.fn(),
}))

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return {
    ...actual,
    listAssistants: vi.fn(),
    createAssistant: vi.fn(),
    updateAssistant: vi.fn(),
    revokeAssistant: vi.fn(),
    deleteAssistant: vi.fn(),
    listAssistantActivity: vi.fn(),
  }
})

import { useAccounts } from '@/hooks/use-accounts'
import {
  createAssistant,
  deleteAssistant,
  listAssistantActivity,
  listAssistants,
  revokeAssistant,
  updateAssistant,
} from '@/lib/api'

const ADDRESS = 'https://mail.example.com/mcp'
const writeText = vi.fn<(text: string) => Promise<void>>()
const SECRET = `imapio_ac_${'A'.repeat(43)}`

function account(id: string, address: string): AccountListItem {
  return { id, imapUsername: address, address, isPrimary: id === 'acc-1', credentialStatus: 'ok' }
}

const ACCOUNTS = [account('acc-1', 'alice@example.com'), account('acc-2', 'bob@example.org')]

function connection(overrides: Partial<AssistantConnection>): AssistantConnection {
  return {
    id: 'c1',
    name: 'Helper',
    permission: 'read',
    accounts: [{ id: 'acc-1', address: 'alice@example.com' }],
    origin: 'secret',
    createdAt: '2026-11-01T10:00:00Z',
    lastUsedAt: null,
    revokedAt: null,
    ...overrides,
  }
}

const claude = connection({
  id: 'c2',
  name: 'Claude',
  permission: 'draft',
  accounts: [
    { id: 'acc-1', address: 'alice@example.com' },
    { id: 'acc-2', address: 'bob@example.org' },
  ],
  origin: 'sign_in',
  createdAt: '2026-11-20T10:00:00Z',
  lastUsedAt: '2026-11-28T09:30:00Z',
})
const helper = connection({})

function entry(overrides: Partial<AssistantActivityEntry>): AssistantActivityEntry {
  return {
    id: 1,
    at: '2026-11-28T09:30:00Z',
    tool: 'search_messages',
    account: { id: 'acc-1', address: 'alice@example.com' },
    folder: 'INBOX',
    count: null,
    draftUid: null,
    outcome: 'ok',
    reason: null,
    ...overrides,
  }
}

/** The section as the Settings page mounts it: fed by the real hook, so adds, revokes and
 * deletes go through the same list the page holds. */
function Section() {
  return <AssistantsSettingsSection assistants={useAssistants()} />
}

function render(ui: ReactElement, options?: RenderOptions) {
  return rtlRender(ui, { wrapper: NotifyProvider, ...options })
}

async function renderListed(connections: AssistantConnection[]) {
  vi.mocked(listAssistants).mockResolvedValue({ address: ADDRESS, connections })
  render(<Section />)
  await screen.findByRole('button', { name: 'Add assistant…' })
}

/** A connection's row once the list has loaded. */
async function screenRow(name: string): Promise<HTMLElement> {
  await screen.findByText(name)
  return row(name)
}

/** A connection's row, found by its name. */
function row(name: string): HTMLElement {
  const item = screen.getByText(name).closest('li')
  if (item === null) throw new Error(`no row for ${name}`)
  return item
}

describe('AssistantsSettingsSection', () => {
  beforeEach(() => {
    vi.mocked(listAssistants).mockReset()
    vi.mocked(createAssistant).mockReset()
    vi.mocked(updateAssistant).mockReset()
    vi.mocked(revokeAssistant).mockReset()
    vi.mocked(deleteAssistant).mockReset()
    vi.mocked(listAssistantActivity).mockReset()
    vi.mocked(useAccounts).mockReturnValue({ data: ACCOUNTS, error: null, loading: false, refetch: vi.fn() } satisfies UseAccountsResult)
    writeText.mockReset()
    writeText.mockResolvedValue(undefined)
    // jsdom has no clipboard; Copy secret writes to this one.
    Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true })
  })

  describe('the list', () => {
    it('lists connections in the order the server sends them, newest first, with accounts, permission and last use', async () => {
      await renderListed([claude, helper])

      const rows = screen.getAllByRole('listitem')
      expect(rows).toHaveLength(2)
      expect(rows[0]).toHaveTextContent('Claude')
      expect(rows[1]).toHaveTextContent('Helper')
      expect(rows[0]).toHaveTextContent('alice@example.com, bob@example.org')
      expect(rows[0]).toHaveTextContent(/Read and draft · Last used: \S/)
      expect(rows[1]).toHaveTextContent('Read · Never used')
      expect(within(rows[0]).queryByText('Revoked')).not.toBeInTheDocument()
      // Connected by signing in from a web assistant, so tagged; a pasted secret isn't.
      expect(within(rows[0]).getByText('Signed in')).toBeInTheDocument()
      expect(within(rows[1]).queryByText('Signed in')).not.toBeInTheDocument()
    })

    it('mutes a revoked connection and tags it Revoked', async () => {
      await renderListed([{ ...helper, revokedAt: '2026-11-29T10:00:00Z' }])

      expect(screen.getByText('Helper')).toHaveClass('text-muted-foreground')
      expect(within(row('Helper')).getByText('Revoked')).toBeInTheDocument()
    })

    it('says so when there are none, with the one add button inside the empty list', async () => {
      await renderListed([])

      const empty = screen.getByText('No assistants yet.')
      const add = screen.getAllByRole('button', { name: 'Add assistant…' })
      expect(add).toHaveLength(1)
      expect(empty.parentElement).toContainElement(add[0])
      expect(add[0].closest('header')).toBeNull()
    })

    it('puts the add button beside the title once there are assistants', async () => {
      await renderListed([helper])

      const add = screen.getAllByRole('button', { name: 'Add assistant…' })
      expect(add).toHaveLength(1)
      expect(add[0].closest('header')).not.toBeNull()
      expect(screen.queryByText('No assistants yet.')).not.toBeInTheDocument()
    })

    it('shows a load failure with Retry, which asks again', async () => {
      vi.mocked(listAssistants).mockRejectedValueOnce(new ApiError({ status: 500, code: undefined, message: 'boom' }))
      vi.mocked(listAssistants).mockResolvedValueOnce({ address: ADDRESS, connections: [helper] })
      render(<Section />)

      const alert = await screen.findByRole('alert')
      expect(alert).toHaveTextContent('Could not load assistants')
      expect(alert).toHaveAttribute('data-slot', 'notice')
      fireEvent.click(within(alert).getByRole('button', { name: 'Retry' }))

      expect(await screen.findByText('Helper')).toBeInTheDocument()
      expect(listAssistants).toHaveBeenCalledTimes(2)
    })
  })

  describe('turned off by the operator', () => {
    it('the hook reports off, with no data and no error', async () => {
      vi.mocked(listAssistants).mockRejectedValue(new ApiError({ status: 404, code: 'assistants_off', message: 'off' }))

      const { result } = renderHook(() => useAssistants())

      await waitFor(() => expect(result.current.off).toBe(true))
      expect(result.current.data).toBeNull()
      expect(result.current.error).toBeNull()
    })

    it('the section shows no failure and offers no add', async () => {
      vi.mocked(listAssistants).mockRejectedValue(new ApiError({ status: 404, code: 'assistants_off', message: 'off' }))

      render(<Section />)

      await waitFor(() => expect(listAssistants).toHaveBeenCalled())
      expect(screen.queryByRole('alert')).not.toBeInTheDocument()
      expect(screen.queryByText('Could not load assistants')).not.toBeInTheDocument()
      expect(screen.queryByRole('button', { name: 'Add assistant…' })).not.toBeInTheDocument()
    })
  })

  describe('adding', () => {
    /** Opens Add, fills it in and adds it; resolves with the dialog showing the secret. */
    async function addClaude() {
      const created = connection({ id: 'c3', name: 'Claude', permission: 'draft', createdAt: '2026-11-29T10:00:00Z' })
      vi.mocked(createAssistant).mockResolvedValue({ connection: created, secret: SECRET })
      await renderListed([helper])

      fireEvent.click(screen.getByRole('button', { name: 'Add assistant…' }))
      const dialog = await screen.findByRole('dialog', { name: 'Add assistant' })
      fireEvent.change(within(dialog).getByLabelText('Name'), { target: { value: '  Claude  ' } })
      fireEvent.click(within(dialog).getByRole('checkbox', { name: 'alice@example.com' }))
      fireEvent.click(within(dialog).getByRole('button', { name: 'Read and draft' }))
      fireEvent.click(within(dialog).getByRole('button', { name: 'Add' }))

      return screen.findByRole('dialog', { name: 'Assistant added' })
    }

    it('sends the trimmed name, permission and accounts, shows the secret and address once, and drops the secret on close', async () => {
      const dialog = await addClaude()

      expect(createAssistant).toHaveBeenCalledWith({ name: 'Claude', permission: 'draft', accountIds: ['acc-1'] })
      expect(within(dialog).getByLabelText('Secret')).toHaveValue(SECRET)
      expect(within(dialog).getByLabelText('Address')).toHaveValue(ADDRESS)

      fireEvent.click(within(dialog).getByRole('button', { name: 'Copy secret' }))
      expect(await within(dialog).findByRole('button', { name: 'Copied' })).toBeInTheDocument()
      expect(writeText).toHaveBeenCalledWith(SECRET)

      // Copied, so Done closes at once.
      fireEvent.click(within(dialog).getByRole('button', { name: 'Done' }))
      await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
      expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
      expect(screen.queryByDisplayValue(SECRET)).not.toBeInTheDocument()

      // The new connection goes first, as the server would list it.
      const rows = screen.getAllByRole('listitem')
      expect(rows[0]).toHaveTextContent('Claude')
      expect(rows[1]).toHaveTextContent('Helper')

      fireEvent.click(screen.getByRole('button', { name: 'Add assistant…' }))
      const again = await screen.findByRole('dialog', { name: 'Add assistant' })
      expect(within(again).queryByLabelText('Secret')).not.toBeInTheDocument()
      expect(within(again).getByLabelText('Name')).toHaveValue('')
      expect(screen.queryByDisplayValue(SECRET)).not.toBeInTheDocument()
    })

    it('asks before Done closes an uncopied secret, and Cancel keeps it', async () => {
      const dialog = await addClaude()

      fireEvent.click(within(dialog).getByRole('button', { name: 'Done' }))
      const confirm = await screen.findByRole('alertdialog', { name: 'Close without copying the secret?' })
      fireEvent.click(within(confirm).getByRole('button', { name: 'Cancel' }))

      await waitFor(() => expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument())
      expect(screen.getByDisplayValue(SECRET)).toBeInTheDocument()
    })

    it('asks before the close button drops an uncopied secret, then closes', async () => {
      const dialog = await addClaude()

      fireEvent.click(within(dialog).getByRole('button', { name: 'Close' }))
      const confirm = await screen.findByRole('alertdialog', { name: 'Close without copying the secret?' })
      expect(screen.getByDisplayValue(SECRET)).toBeInTheDocument()
      fireEvent.click(within(confirm).getByRole('button', { name: 'Close' }))

      await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
      expect(screen.queryByDisplayValue(SECRET)).not.toBeInTheDocument()
    })

    it('a failed copy still counts as not copied', async () => {
      writeText.mockRejectedValue(new Error('denied'))
      const dialog = await addClaude()

      fireEvent.click(within(dialog).getByRole('button', { name: 'Copy secret' }))
      await waitFor(() => expect(writeText).toHaveBeenCalled())
      expect(within(dialog).getByRole('button', { name: 'Copy secret' })).toBeInTheDocument()
      fireEvent.click(within(dialog).getByRole('button', { name: 'Done' }))

      expect(await screen.findByRole('alertdialog', { name: 'Close without copying the secret?' })).toBeInTheDocument()
    })

    it('shows each account once to assistive tech, and ticking one clears the accounts error', async () => {
      await renderListed([])

      fireEvent.click(screen.getByRole('button', { name: 'Add assistant…' }))
      const dialog = await screen.findByRole('dialog', { name: 'Add assistant' })
      expect(within(dialog).getAllByRole('checkbox')).toHaveLength(2)

      fireEvent.change(within(dialog).getByLabelText('Name'), { target: { value: 'Claude' } })
      fireEvent.click(within(dialog).getByRole('button', { name: 'Add' }))
      expect(await within(dialog).findByRole('alert')).toHaveTextContent('Choose at least one account.')

      fireEvent.click(within(dialog).getByRole('checkbox', { name: 'bob@example.org' }))
      await waitFor(() => expect(within(dialog).queryByRole('alert')).not.toBeInTheDocument())
      expect(createAssistant).not.toHaveBeenCalled()
    })

    it('Cancel closes the form without saving', async () => {
      await renderListed([])

      fireEvent.click(screen.getByRole('button', { name: 'Add assistant…' }))
      const dialog = await screen.findByRole('dialog', { name: 'Add assistant' })
      fireEvent.click(within(dialog).getByRole('button', { name: 'Cancel' }))

      await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
      expect(createAssistant).not.toHaveBeenCalled()
    })

    it('shows invalid_name from the server on the name field and keeps the dialog open', async () => {
      vi.mocked(createAssistant).mockRejectedValue(
        new ApiError({ status: 400, code: 'invalid_name', message: 'name: must be 1 to 80 characters' }),
      )
      await renderListed([])

      fireEvent.click(screen.getByRole('button', { name: 'Add assistant…' }))
      const dialog = await screen.findByRole('dialog', { name: 'Add assistant' })
      fireEvent.change(within(dialog).getByLabelText('Name'), { target: { value: 'Claude' } })
      fireEvent.click(within(dialog).getByRole('checkbox', { name: 'alice@example.com' }))
      fireEvent.click(within(dialog).getByRole('button', { name: 'Add' }))

      expect(await within(dialog).findByRole('alert')).toHaveTextContent('Use 1 to 80 characters.')
      expect(within(dialog).getByLabelText('Name')).toHaveAttribute('aria-invalid', 'true')
      expect(within(dialog).queryByLabelText('Secret')).not.toBeInTheDocument()
      expect(screen.getByText('No assistants yet.')).toBeInTheDocument()
    })

    it('shows invalid_accounts from the server under the accounts', async () => {
      vi.mocked(createAssistant).mockRejectedValue(
        new ApiError({ status: 400, code: 'invalid_accounts', message: 'accountIds: not yours' }),
      )
      await renderListed([])

      fireEvent.click(screen.getByRole('button', { name: 'Add assistant…' }))
      const dialog = await screen.findByRole('dialog', { name: 'Add assistant' })
      fireEvent.change(within(dialog).getByLabelText('Name'), { target: { value: 'Claude' } })
      fireEvent.click(within(dialog).getByRole('checkbox', { name: 'bob@example.org' }))
      fireEvent.click(within(dialog).getByRole('button', { name: 'Add' }))

      expect(await within(dialog).findByRole('alert')).toHaveTextContent('Choose at least one account.')
      expect(within(dialog).queryByLabelText('Secret')).not.toBeInTheDocument()
    })
  })

  describe('revoking and deleting', () => {
    it('revokes after its confirmation and marks the row Revoked', async () => {
      vi.mocked(revokeAssistant).mockResolvedValue({ ...claude, revokedAt: '2026-11-29T10:00:00Z' })
      await renderListed([claude, helper])

      fireEvent.click(within(row('Claude')).getByRole('button', { name: 'Edit…' }))
      const dialog = await screen.findByRole('dialog', { name: 'Edit assistant' })
      // While it's live, Delete isn't offered: it's revoked first.
      expect(within(dialog).queryByRole('button', { name: 'Delete…' })).not.toBeInTheDocument()
      expect(within(dialog).getByRole('button', { name: 'Cancel' })).toBeInTheDocument()
      fireEvent.click(within(dialog).getByRole('button', { name: 'Revoke…' }))

      const confirm = await screen.findByRole('alertdialog', { name: 'Revoke Claude?' })
      expect(revokeAssistant).not.toHaveBeenCalled()
      fireEvent.click(within(confirm).getByRole('button', { name: 'Revoke' }))

      await waitFor(() => expect(revokeAssistant).toHaveBeenCalledWith('c2'))
      expect(await within(row('Claude')).findByText('Revoked')).toBeInTheDocument()
    })

    it('Cancel in the revoke confirmation revokes nothing', async () => {
      await renderListed([claude])

      fireEvent.click(within(row('Claude')).getByRole('button', { name: 'Edit…' }))
      fireEvent.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Revoke…' }))
      fireEvent.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Cancel' }))

      await waitFor(() => expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument())
      expect(revokeAssistant).not.toHaveBeenCalled()
    })

    it('a live connection offers Revoke, not Delete, in its menu', async () => {
      await renderListed([claude])

      fireEvent.contextMenu(screen.getByText('Claude'))
      const items = await screen.findAllByRole('menuitem')
      expect(items.map((item) => item.textContent)).toEqual(['Edit…', 'Revoke…'])
    })

    it('deletes a revoked connection after its confirmation and drops the row', async () => {
      vi.mocked(deleteAssistant).mockResolvedValue(undefined)
      await renderListed([claude, { ...helper, revokedAt: '2026-11-29T10:00:00Z' }])

      fireEvent.click(within(row('Helper')).getByRole('button', { name: 'Edit…' }))
      fireEvent.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Delete…' }))

      const confirm = await screen.findByRole('alertdialog', { name: 'Delete Helper?' })
      expect(deleteAssistant).not.toHaveBeenCalled()
      fireEvent.click(within(confirm).getByRole('button', { name: 'Delete' }))

      await waitFor(() => expect(deleteAssistant).toHaveBeenCalledWith('c1'))
      await waitFor(() => expect(screen.queryByText('Helper')).not.toBeInTheDocument())
      expect(screen.getByText('Claude')).toBeInTheDocument()
    })

    it('offline, Revoke and Save stay in view but do nothing', async () => {
      vi.mocked(listAssistants).mockResolvedValue({ address: ADDRESS, connections: [claude] })
      render(
        <AppConnectionContext
          value={{ offline: true, eigenpostDown: false, mailDown: false, setEigenpostDown: () => {}, setMailDown: () => {} }}
        >
          <Section />
        </AppConnectionContext>,
      )

      fireEvent.click(within(await screenRow('Claude')).getByRole('button', { name: 'Edit…' }))
      const dialog = await screen.findByRole('dialog', { name: 'Edit assistant' })
      for (const name of ['Revoke…', 'Save']) {
        const button = within(dialog).getByRole('button', { name })
        expect(button).toHaveAttribute('aria-disabled', 'true')
        expect(button).toHaveAttribute('aria-description', 'Offline')
      }
      fireEvent.click(within(dialog).getByRole('button', { name: 'Revoke…' }))
      expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
    })

    it('a revoked connection offers only rename and delete', async () => {
      const revoked = { ...claude, revokedAt: '2026-11-29T10:00:00Z' }
      vi.mocked(updateAssistant).mockResolvedValue({ ...revoked, name: 'Old Claude' })
      await renderListed([revoked])

      fireEvent.contextMenu(screen.getByText('Claude'))
      const items = await screen.findAllByRole('menuitem')
      expect(items.map((item) => item.textContent)).toEqual(['Edit…', 'Delete…'])
      fireEvent.click(screen.getByRole('menuitem', { name: 'Edit…' }))

      const dialog = await screen.findByRole('dialog', { name: 'Edit assistant' })
      expect(within(dialog).queryByText('Accounts')).not.toBeInTheDocument()
      expect(within(dialog).queryByText('Permission')).not.toBeInTheDocument()
      expect(within(dialog).queryByRole('button', { name: 'Revoke…' })).not.toBeInTheDocument()
      expect(within(dialog).getByRole('button', { name: 'Delete…' })).toBeInTheDocument()

      fireEvent.change(within(dialog).getByLabelText('Name'), { target: { value: ' Old Claude ' } })
      fireEvent.click(within(dialog).getByRole('button', { name: 'Save' }))

      await waitFor(() => expect(updateAssistant).toHaveBeenCalledWith('c2', { name: 'Old Claude' }))
      expect(await screen.findByText('Old Claude')).toBeInTheDocument()
    })
  })

  describe('activity', () => {
    it('lists a page and asks for the next with before set to next', async () => {
      vi.mocked(listAssistantActivity)
        .mockResolvedValueOnce({
          entries: [
            entry({ id: 50, count: 3 }),
            entry({ id: 49, tool: 'create_draft', folder: 'Drafts', outcome: 'refused', reason: 'permission' }),
          ],
          next: 49,
        })
        .mockResolvedValueOnce({ entries: [entry({ id: 12, tool: 'read_message' })], next: null })
      await renderListed([claude])

      const toggle = within(row('Claude')).getByRole('button', { name: 'Activity' })
      expect(toggle).toHaveAttribute('aria-expanded', 'false')
      fireEvent.click(toggle)
      expect(toggle).toHaveAttribute('aria-expanded', 'true')
      // Seen as well as announced: the chevron turns.
      expect(toggle.querySelector('svg')).toHaveClass('rotate-180')

      const activity = await screen.findByRole('region', { name: 'Activity' })
      expect(listAssistantActivity).toHaveBeenCalledWith('c2')
      expect(await within(activity).findByText('Search')).toBeInTheDocument()
      expect(within(activity).getByText('3 messages')).toBeInTheDocument()
      expect(within(activity).getByText('New draft')).toBeInTheDocument()
      expect(within(activity).getByText('Refused: not allowed')).toBeInTheDocument()
      expect(within(activity).getByText('alice@example.com · Drafts')).toBeInTheDocument()

      fireEvent.click(within(activity).getByRole('button', { name: 'More' }))

      await waitFor(() => expect(listAssistantActivity).toHaveBeenLastCalledWith('c2', 49))
      expect(await within(activity).findByText('Read message')).toBeInTheDocument()
      expect(within(activity).getByText('Search')).toBeInTheDocument()
      expect(within(activity).queryByRole('button', { name: 'More' })).not.toBeInTheDocument()
    })

    it('leaves the account off entries when the connection has only one', async () => {
      vi.mocked(listAssistantActivity).mockResolvedValue({ entries: [entry({ count: 2 })], next: null })
      await renderListed([helper])

      fireEvent.click(within(row('Helper')).getByRole('button', { name: 'Activity' }))

      const activity = await screen.findByRole('region', { name: 'Activity' })
      expect(await within(activity).findByText('2 messages')).toBeInTheDocument()
      expect(within(activity).getByText('INBOX')).toBeInTheDocument()
      expect(within(activity).queryByText(/alice@example\.com/)).not.toBeInTheDocument()
    })

    it('says so when there is none', async () => {
      vi.mocked(listAssistantActivity).mockResolvedValue({ entries: [], next: null })
      await renderListed([helper])

      fireEvent.click(within(row('Helper')).getByRole('button', { name: 'Activity' }))

      expect(await screen.findByText('No activity')).toBeInTheDocument()
    })
  })
})
