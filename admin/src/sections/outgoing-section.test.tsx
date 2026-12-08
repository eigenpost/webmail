/** Outgoing mail: the queue's actions, one at a time or together, and finished deliveries with the reason. */
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError, addHoldRule, listDomains, listHoldRules, listMailboxes, listQueue, listQueueHistory, queueAction, removeQueued, retryQueued } from '@eigenpost/api'
import type { QueuedMessage } from '@eigenpost/api/types'
import { domain, pageLocation, renderPage } from '@/test-render'
import { OutgoingSection } from '@/sections/outgoing-section'

vi.mock('@eigenpost/api', () => import('@/test-api').then((m) => m.mockedApi()))

function queued(id: string, to: string, rest: Partial<QueuedMessage> = {}): QueuedMessage {
  return {
    id,
    from: 'alice@example.org',
    to,
    subject: 'Lunch',
    size: 2048,
    queuedAt: '2026-11-30T09:00:00Z',
    attempts: 3,
    maxAttempts: 8,
    nextAttemptAt: '2026-11-30T12:00:00Z',
    lastAttemptAt: '2026-11-30T10:00:00Z',
    lastError: null,
    held: false,
    ...rest,
  }
}

// Menus and dialogs animate in; jsdom never ends the animation's pointer-events: none.
const setup = () => userEvent.setup({ pointerEventsCheck: 0 })

beforeEach(() => {
  vi.clearAllMocks()
  localStorage.clear()
  vi.mocked(listDomains).mockResolvedValue([domain('example.org')])
  vi.mocked(listQueue).mockResolvedValue([
    queued('1', 'bob@example.net', { lastError: '550 5.1.1 user unknown' }),
    queued('2', 'carol@example.net'),
    queued('3', 'dave@example.net'),
  ])
  vi.mocked(listQueueHistory).mockResolvedValue([])
})

async function waiting() {
  return screen.findByRole('table', { name: 'Waiting to send' })
}

describe('Outgoing mail: waiting', () => {
  it('shows the last error in plain words, the server’s text kept behind it', async () => {
    renderPage(<OutgoingSection />, '/outgoing')
    const table = await waiting()
    const reason = within(table).getByText('No such recipient')
    expect(reason).toHaveAccessibleDescription('550 5.1.1 user unknown')
    expect(within(table).getByText('3 of 8')).toBeInTheDocument()
  })

  it('retries one message now from its row', async () => {
    const user = setup()
    vi.mocked(retryQueued).mockResolvedValue(undefined)
    renderPage(<OutgoingSection />, '/outgoing')
    await waiting()
    await user.click(screen.getByRole('button', { name: 'Actions for bob@example.net' }))
    await user.click(await screen.findByRole('menuitem', { name: 'Retry now' }))
    await waitFor(() => expect(retryQueued).toHaveBeenCalledWith('1'))
  })

  it('removes one message only after asking', async () => {
    const user = setup()
    vi.mocked(removeQueued).mockResolvedValue(undefined)
    renderPage(<OutgoingSection />, '/outgoing')
    await waiting()
    await user.click(screen.getByRole('button', { name: 'Actions for bob@example.net' }))
    await user.click(await screen.findByRole('menuitem', { name: 'Remove…' }))
    const dialog = await screen.findByRole('alertdialog', { name: 'Remove the message to bob@example.net?' })
    expect(removeQueued).not.toHaveBeenCalled()
    await user.click(within(dialog).getByRole('button', { name: 'Remove' }))
    await waitFor(() => expect(removeQueued).toHaveBeenCalledWith('1'))
  })

  it('retries ticked messages together, saying which were no longer waiting', async () => {
    const user = setup()
    vi.mocked(queueAction).mockResolvedValue({ done: ['2'], gone: ['3'] })
    renderPage(<OutgoingSection />, '/outgoing')
    await waiting()
    await user.click(screen.getByRole('checkbox', { name: 'Select carol@example.net' }))
    await user.click(screen.getByRole('checkbox', { name: 'Select dave@example.net' }))
    await user.click(within(screen.getByRole('toolbar', { name: 'Selected rows' })).getByRole('button', { name: 'Retry now' }))
    await waitFor(() => expect(queueAction).toHaveBeenCalledWith('retry', ['2', '3']))
    expect(await screen.findByText('Retrying; 1 was no longer waiting')).toBeInTheDocument()
    // The list catches up.
    await waitFor(() => expect(listQueue).toHaveBeenCalledTimes(2))
  })

  it('removes ticked messages together after asking', async () => {
    const user = setup()
    vi.mocked(queueAction).mockResolvedValue({ done: ['1', '2', '3'], gone: [] })
    renderPage(<OutgoingSection />, '/outgoing')
    await waiting()
    await user.click(screen.getByRole('checkbox', { name: 'Select all on this page' }))
    await user.click(within(screen.getByRole('toolbar', { name: 'Selected rows' })).getByRole('button', { name: 'Remove…' }))
    const dialog = await screen.findByRole('alertdialog', { name: 'Remove 3 messages?' })
    await user.click(within(dialog).getByRole('button', { name: 'Remove' }))
    await waitFor(() => expect(queueAction).toHaveBeenCalledWith('remove', ['1', '2', '3']))
  })
})

describe('Outgoing mail: finished', () => {
  it('shows failed deliveries with the reason, in the order the server gives', async () => {
    vi.mocked(listQueueHistory).mockResolvedValue([
      { id: '9', from: 'alice@example.org', to: 'erin@example.net', subject: '', finishedAt: '2026-11-30T08:00:00Z', delivered: false, attempts: 8, lastError: 'dial tcp: connection refused' },
      { id: '8', from: 'alice@example.org', to: 'frank@example.net', subject: 'Hi', finishedAt: '2026-11-30T09:00:00Z', delivered: true, attempts: 1, lastError: null },
    ])
    renderPage(<OutgoingSection />, '/outgoing')
    const table = await screen.findByRole('table', { name: 'Finished' })
    const rows = within(table).getAllByRole('row').slice(1)
    expect(rows[0]).toHaveTextContent('erin@example.net')
    expect(within(rows[0]!).getByText('Failed')).toBeInTheDocument()
    expect(within(rows[0]!).getByText('Their server refused the connection')).toBeInTheDocument()
    expect(within(rows[0]!).getByText('(no subject)')).toBeInTheDocument()
    expect(within(rows[1]!).getByText('Delivered')).toBeInTheDocument()
    expect(screen.getByText('2 · 1 failed')).toBeInTheDocument()
  })

  it('shows another period on asking', async () => {
    const user = setup()
    renderPage(<OutgoingSection />, '/outgoing')
    await user.click(await screen.findByRole('radio', { name: '30 days' }))
    await waitFor(() => expect(listQueueHistory).toHaveBeenCalledWith(30, {}))
  })
})

describe('Outgoing mail: hold rules', () => {
  beforeEach(() => {
    vi.mocked(listHoldRules).mockResolvedValue([])
    vi.mocked(listMailboxes).mockResolvedValue([{ address: 'alice@example.org', addresses: [], disabled: false, system: false }])
  })

  async function openDialog(user: ReturnType<typeof setup>) {
    await user.click(await screen.findByRole('button', { name: 'Add hold rule…' }))
    return screen.findByRole('dialog', { name: 'Add hold rule' })
  }

  it('asks for a mailbox or a domain before sending anything', async () => {
    const user = setup()
    renderPage(<OutgoingSection />, '/outgoing')
    const dialog = await openDialog(user)
    await user.click(within(dialog).getByRole('button', { name: 'Add rule' }))
    expect(await within(dialog).findByText('Choose a mailbox or a domain')).toBeInTheDocument()
    expect(addHoldRule).not.toHaveBeenCalled()
  })

  it('refuses a domain that isn’t one, under its field', async () => {
    const user = setup()
    renderPage(<OutgoingSection />, '/outgoing')
    const dialog = await openDialog(user)
    const sender = within(dialog).getByLabelText('Sender domain')
    await user.type(sender, 'not a domain')
    await user.click(within(dialog).getByRole('button', { name: 'Add rule' }))
    await waitFor(() => expect(sender).toHaveAccessibleDescription('Not a valid domain'))
    expect(sender).toHaveAttribute('aria-invalid', 'true')
    expect(addHoldRule).not.toHaveBeenCalled()
  })

  it('adds a rule for a recipient domain and lists it', async () => {
    const user = setup()
    vi.mocked(addHoldRule).mockResolvedValue({ id: '1', mailbox: '', senderDomain: '', recipientDomain: 'example.net' })
    renderPage(<OutgoingSection />, '/outgoing')
    const dialog = await openDialog(user)
    await user.type(within(dialog).getByLabelText('Recipient domain'), ' Example.NET ')
    vi.mocked(listHoldRules).mockResolvedValue([{ id: '1', mailbox: '', senderDomain: '', recipientDomain: 'example.net' }])
    await user.click(within(dialog).getByRole('button', { name: 'Add rule' }))
    await waitFor(() => expect(addHoldRule).toHaveBeenCalledWith({ mailbox: '', senderDomain: '', recipientDomain: 'example.net' }))
    expect(await screen.findByText('To example.net')).toBeInTheDocument()
    expect(screen.queryByRole('dialog', { name: 'Add hold rule' })).not.toBeInTheDocument()
  })

  it.each([
    ['mailbox', 'Mailbox'],
    ['senderDomain', 'Sender domain'],
    ['recipientDomain', 'Recipient domain'],
  ])('shows the server’s refusal of %s under that field', async (field, label) => {
    const user = setup()
    vi.mocked(addHoldRule).mockRejectedValue(new ApiError({ status: 400, code: 'invalid_request', message: 'Not allowed here', field }))
    renderPage(<OutgoingSection />, '/outgoing')
    const dialog = await openDialog(user)
    await user.type(within(dialog).getByLabelText('Recipient domain'), 'example.net')
    await user.click(within(dialog).getByRole('button', { name: 'Add rule' }))
    const control = within(dialog).getByLabelText(label)
    await waitFor(() => expect(control).toHaveAccessibleDescription('Not allowed here'))
    await waitFor(() => expect(control).toHaveFocus())
  })
})

describe('Outgoing mail: finished, filtered', () => {
  it('reads its filters from the address and asks the server for them', async () => {
    renderPage(<OutgoingSection />, '/outgoing?days=30&mailbox=alice%40example.org&result=failed')
    await waitFor(() => expect(listQueueHistory).toHaveBeenCalledWith(30, { mailbox: 'alice@example.org', result: 'failed' }))
    expect(screen.getByRole('combobox', { name: 'Result, Not delivered' })).toBeInTheDocument()
    expect(screen.getByRole('combobox', { name: 'Mailbox, alice@example.org' })).toBeInTheDocument()
  })

  it('puts a chosen result into the address, as Not delivered', async () => {
    const user = setup()
    renderPage(<OutgoingSection />, '/outgoing')
    await user.click(await screen.findByRole('combobox', { name: 'Result, All results' }))
    await user.click(await screen.findByRole('option', { name: 'Not delivered' }))
    await waitFor(() => expect(pageLocation().searchParams.get('result')).toBe('failed'))
    await waitFor(() => expect(listQueueHistory).toHaveBeenLastCalledWith(7, { result: 'failed' }))
  })

  it('counts without "0 failed" when every delivery went through', async () => {
    vi.mocked(listQueueHistory).mockResolvedValue([
      { id: '8', from: 'alice@example.org', to: 'frank@example.net', subject: 'Hi', finishedAt: '2026-11-30T09:00:00Z', delivered: true, attempts: 1, lastError: null },
    ])
    renderPage(<OutgoingSection />, '/outgoing')
    await screen.findByRole('table', { name: 'Finished' })
    const heading = screen.getByRole('heading', { name: /^Finished/ })
    expect(heading).toHaveTextContent('1')
    expect(heading).not.toHaveTextContent('failed')
  })
})
