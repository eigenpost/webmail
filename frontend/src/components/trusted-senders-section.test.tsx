import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { TrustedSendersSection } from '@/components/trusted-senders-section'
import { TrustedSendersProvider } from '@/context/trusted-senders-provider'

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return { ...actual, listTrustedSenders: vi.fn(), untrustSender: vi.fn() }
})

import { listTrustedSenders, untrustSender } from '@/lib/api'

const mockedList = vi.mocked(listTrustedSenders)
const mockedUntrust = vi.mocked(untrustSender)

const alice = { address: 'alice@example.com', createdAt: '2026-01-01T00:00:00Z' }
const bob = { address: 'bob@example.org', createdAt: '2026-01-02T00:00:00Z' }

function renderSection() {
  return render(
    <TrustedSendersProvider>
      <TrustedSendersSection />
    </TrustedSendersProvider>,
  )
}

describe('TrustedSendersSection', () => {
  beforeEach(() => {
    mockedList.mockReset()
    mockedUntrust.mockReset()
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('says what trusted senders are and how to add one', async () => {
    mockedList.mockResolvedValue([])
    renderSection()

    expect(screen.getByRole('heading', { name: 'Trusted senders' })).toBeInTheDocument()
    expect(
      screen.getByText(
        'Senders whose remote images always load. Add one from a message\'s "Remote images hidden" bar.',
      ),
    ).toBeInTheDocument()
    await waitFor(() => expect(mockedList).toHaveBeenCalled())
  })

  it('lists the trusted addresses', async () => {
    mockedList.mockResolvedValue([alice, bob])

    renderSection()

    expect(await screen.findByText('alice@example.com')).toBeInTheDocument()
    expect(screen.getByText('bob@example.org')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Remove alice@example.com' })).toBeInTheDocument()
    expect(mockedList).toHaveBeenCalledTimes(1)
  })

  it('shows the empty state', async () => {
    mockedList.mockResolvedValue([])

    renderSection()

    expect(await screen.findByText('No trusted senders.')).toBeInTheDocument()
  })

  it('Remove deletes the address and drops its row', async () => {
    mockedList.mockResolvedValueOnce([alice, bob]).mockResolvedValue([bob])
    mockedUntrust.mockResolvedValueOnce(undefined)

    renderSection()

    fireEvent.click(await screen.findByRole('button', { name: 'Remove alice@example.com' }))

    await waitFor(() => expect(screen.queryByText('alice@example.com')).not.toBeInTheDocument())
    expect(mockedUntrust).toHaveBeenCalledWith('alice@example.com')
    expect(screen.getByText('bob@example.org')).toBeInTheDocument()
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
    await waitFor(() => expect(mockedList).toHaveBeenCalledTimes(2))
  })

  it('a failed Remove keeps the row and shows the error inline', async () => {
    vi.spyOn(console, 'warn').mockImplementation(() => {})
    mockedList.mockResolvedValue([alice])
    mockedUntrust.mockRejectedValueOnce(new Error('down'))

    renderSection()

    fireEvent.click(await screen.findByRole('button', { name: 'Remove alice@example.com' }))

    expect(await screen.findByRole('alert')).toHaveTextContent("Couldn't remove alice@example.com")
    expect(screen.getByText('alice@example.com')).toBeInTheDocument()
  })

  it('a failed load shows the error inline, and Retry loads again', async () => {
    vi.spyOn(console, 'warn').mockImplementation(() => {})
    mockedList.mockRejectedValueOnce(new Error('down')).mockResolvedValue([alice])

    renderSection()

    expect(await screen.findByRole('alert')).toHaveTextContent("Couldn't load trusted senders")
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }))

    expect(await screen.findByText('alice@example.com')).toBeInTheDocument()
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
  })
})
