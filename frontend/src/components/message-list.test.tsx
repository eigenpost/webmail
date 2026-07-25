import { render, screen, fireEvent } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { MessageList } from '@/components/message-list'
import { ApiError } from '@/lib/api'
import type { UseMessagesResult, MessageWindow } from '@/hooks/use-messages'
import type { MessageSummary } from '@/lib/api-types'

vi.mock('@/hooks/use-messages', () => ({
  useMessages: vi.fn(),
}))

import { useMessages } from '@/hooks/use-messages'

const mockedUseMessages = vi.mocked(useMessages)

function makeResult(overrides: Partial<UseMessagesResult>): UseMessagesResult {
  return {
    data: null,
    error: null,
    loading: false,
    refetch: vi.fn(),
    ...overrides,
  }
}

function summary(uid: number, subject: string, seen: boolean): MessageSummary {
  return {
    uid,
    envelope: { from: ['a@example.com'], to: ['b@example.com'], subject, date: '2026-07-24T10:00:00Z' },
    flags: seen ? ['\\Seen'] : [],
    size: 100,
  }
}

const page1: MessageSummary[] = [summary(10, 'Newest', true), summary(9, 'Middle', false)]
const page2: MessageSummary[] = [summary(8, 'Oldest', true)]

describe('MessageList', () => {
  it('renders a placeholder when no folder is selected', () => {
    mockedUseMessages.mockReturnValue(makeResult({}))

    render(
      <MessageList accountId="test" folder={null} selectedUid={null} onSelectMessage={vi.fn()} />,
    )
    expect(screen.getByText(/select a folder/i)).toBeInTheDocument()
  })

  it('renders message subjects/from/date from data', () => {
    mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))

    render(
      <MessageList accountId="test" folder="INBOX" selectedUid={null} onSelectMessage={vi.fn()} />,
    )

    expect(screen.getByText('Newest')).toBeInTheDocument()
    expect(screen.getByText('Middle')).toBeInTheDocument()
    expect(screen.getAllByText('a@example.com').length).toBe(2)
  })

  it('shows an unread indicator only for messages missing \\Seen', () => {
    mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))

    render(
      <MessageList accountId="test" folder="INBOX" selectedUid={null} onSelectMessage={vi.fn()} />,
    )

    expect(screen.getAllByLabelText('unread').length).toBe(1)
  })

  it('calls onSelectMessage with the uid when a message is clicked', () => {
    mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
    const onSelectMessage = vi.fn()

    render(
      <MessageList
        accountId="test"
        folder="INBOX"
        selectedUid={null}
        onSelectMessage={onSelectMessage}
      />,
    )
    fireEvent.click(screen.getByText('Newest'))

    expect(onSelectMessage).toHaveBeenCalledWith(10)
  })

  it('highlights the selected message', () => {
    mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))

    render(
      <MessageList accountId="test" folder="INBOX" selectedUid={9} onSelectMessage={vi.fn()} />,
    )

    const button = screen.getByText('Middle').closest('button')
    expect(button).toHaveAttribute('aria-current', 'true')
  })

  it('loads and appends the next page using the oldest loaded uid as the before cursor', () => {
    mockedUseMessages.mockImplementation((_accountId: string, _folder: string | null, win: MessageWindow) => {
      if (win.before === undefined) {
        return makeResult({ data: page1 })
      }
      return makeResult({ data: page2 })
    })

    render(
      <MessageList accountId="test" folder="INBOX" selectedUid={null} onSelectMessage={vi.fn()} />,
    )

    expect(screen.getByText('Newest')).toBeInTheDocument()
    expect(screen.queryByText('Oldest')).not.toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: /load more/i }))

    expect(mockedUseMessages).toHaveBeenLastCalledWith('test', 'INBOX', { limit: 50, before: 9 })
    expect(screen.getByText('Newest')).toBeInTheDocument()
    expect(screen.getByText('Oldest')).toBeInTheDocument()
  })

  it('renders a loading indicator on initial load', () => {
    mockedUseMessages.mockReturnValue(makeResult({ loading: true }))

    render(
      <MessageList accountId="test" folder="INBOX" selectedUid={null} onSelectMessage={vi.fn()} />,
    )

    expect(screen.getByRole('status')).toBeInTheDocument()
  })

  it('renders an empty state when the folder has no messages', () => {
    mockedUseMessages.mockReturnValue(makeResult({ data: [] }))

    render(
      <MessageList accountId="test" folder="INBOX" selectedUid={null} onSelectMessage={vi.fn()} />,
    )

    expect(screen.getByText('No messages in this folder')).toBeInTheDocument()
  })

  it('renders a distinct message for imap_unavailable', () => {
    mockedUseMessages.mockReturnValue(
      makeResult({ error: new ApiError({ status: 502, code: 'imap_unavailable', message: 'x' }) }),
    )

    render(
      <MessageList accountId="test" folder="INBOX" selectedUid={null} onSelectMessage={vi.fn()} />,
    )

    expect(screen.getByText(/mail server unreachable/i)).toBeInTheDocument()
  })

  it('renders a distinct message for reauth_required', () => {
    mockedUseMessages.mockReturnValue(
      makeResult({ error: new ApiError({ status: 401, code: 'reauth_required', message: 'x' }) }),
    )

    render(
      <MessageList accountId="test" folder="INBOX" selectedUid={null} onSelectMessage={vi.fn()} />,
    )

    expect(screen.getByText(/sign in again/i)).toBeInTheDocument()
  })

  it('renders a distinct message for not_found', () => {
    mockedUseMessages.mockReturnValue(
      makeResult({ error: new ApiError({ status: 404, code: 'not_found', message: 'x' }) }),
    )

    render(
      <MessageList accountId="test" folder="INBOX" selectedUid={null} onSelectMessage={vi.fn()} />,
    )

    expect(screen.getByText(/folder not found/i)).toBeInTheDocument()
  })

  it('renders a generic fallback for unknown/other errors', () => {
    mockedUseMessages.mockReturnValue(makeResult({ error: new Error('boom') }))

    render(
      <MessageList accountId="test" folder="INBOX" selectedUid={null} onSelectMessage={vi.fn()} />,
    )

    expect(screen.getByText(/something went wrong/i)).toBeInTheDocument()
  })
})
