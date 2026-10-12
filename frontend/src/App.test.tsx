import { forwardRef, type ReactNode } from 'react'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import App from '@/App'
import type { AppSidebarProps } from '@/components/app-sidebar'
import type { MessageListHandle, MessageListProps } from '@/components/message-list'
import type { MessageViewProps } from '@/components/message-view'
import type { SessionContextValue } from '@/context/session-context'
import type { MessageSummary } from '@/lib/api-types'

vi.mock('@/context/session-context', async () => {
  const actual = await vi.importActual<typeof import('@/context/session-context')>('@/context/session-context')
  return { ...actual, SessionProvider: ({ children }: { children: ReactNode }) => children }
})
vi.mock('@/hooks/use-session', () => ({ useSession: vi.fn() }))
vi.mock('@/hooks/use-accounts', () => ({ useAccounts: vi.fn() }))
vi.mock('@/hooks/use-folders', () => ({ useFolders: vi.fn() }))
vi.mock('@/hooks/use-live-folder', () => ({ useLiveFolder: vi.fn() }))
vi.mock('@/hooks/use-send-message', () => ({ useSendMessage: vi.fn() }))
vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return { ...actual, setMessageFlags: vi.fn() }
})

// The sidebar, list and reading pane are stood in for by buttons that call App's
// handlers; ComposeView is the real one.
vi.mock('@/components/app-sidebar', () => ({
  AppSidebar: ({ folders, onSelectFolder, onCompose }: AppSidebarProps) => (
    <nav>
      <button type="button" onClick={onCompose}>
        New message
      </button>
      {folders?.map((folder) => (
        <button key={folder.name} type="button" onClick={() => onSelectFolder(folder.name)}>
          {`Folder ${folder.name}`}
        </button>
      ))}
    </nav>
  ),
}))
vi.mock('@/components/message-list', () => ({
  MessageList: forwardRef<MessageListHandle, MessageListProps>(function MessageList({ folder, onSelectMessage }, _ref) {
    return (
      <ul aria-label={`List ${folder}`}>
        {messages.map((message) => (
          <li key={message.uid}>
            <button type="button" onClick={() => onSelectMessage(message)}>
              {`Open ${message.envelope.subject}`}
            </button>
          </li>
        ))}
      </ul>
    )
  }),
}))
vi.mock('@/components/message-view', () => ({
  MessageView: ({ uid, onReply }: MessageViewProps) =>
    uid === null ? null : (
      <article aria-label={`Message ${uid}`}>
        <button type="button" onClick={() => onReply?.({ to: 'bob@example.com', subject: `Re: ${uid}`, body: '> hi' })}>
          Reply
        </button>
        <button type="button" onClick={() => onReply?.({ subject: `Fwd: ${uid}`, body: '> hi' })}>
          Forward
        </button>
      </article>
    ),
}))

import { useAccounts } from '@/hooks/use-accounts'
import { useFolders } from '@/hooks/use-folders'
import { useLiveFolder } from '@/hooks/use-live-folder'
import { useSendMessage } from '@/hooks/use-send-message'
import { useSession } from '@/hooks/use-session'

function makeMessage(uid: number): MessageSummary {
  return {
    uid,
    envelope: {
      from: [{ name: 'Bob', mailbox: 'bob', host: 'example.com', email: 'bob@example.com' }],
      to: [{ name: 'Alice', mailbox: 'alice', host: 'example.com', email: 'alice@example.com' }],
      subject: `message ${uid}`,
      date: '2026-01-01T00:00:00Z',
    },
    flags: ['\\Seen'],
    size: 100,
    snippet: '',
    hasAttachments: false,
  }
}

const messages = [makeMessage(1), makeMessage(2)]

function makeSession(): SessionContextValue {
  return {
    session: { status: 'authenticated', userId: 'user-1', isAdministrator: false, twoFactorEnabled: false },
    activeAccountId: 'acct-1',
    setAuthenticated: vi.fn(),
    setTwoFactorPending: vi.fn(),
    setUnauthenticated: vi.fn(),
    setActiveAccountId: vi.fn(),
    setTwoFactorEnabled: vi.fn(),
  }
}

beforeEach(() => {
  vi.mocked(useSession).mockReturnValue(makeSession())
  vi.mocked(useAccounts).mockReturnValue({
    data: [{ id: 'acct-1', imapUsername: 'alice@example.com', isPrimary: true, credentialStatus: 'ok' }],
    error: null,
    loading: false,
    refetch: vi.fn(),
  })
  vi.mocked(useFolders).mockReturnValue({
    data: [
      { name: 'INBOX', delimiter: '/', attributes: [], uidValidity: 1, exists: 2, unseen: 0 },
      { name: 'Work', delimiter: '/', attributes: [], uidValidity: 1, exists: 0, unseen: 0 },
    ],
    specialFolders: { trash: null, archive: null },
    error: null,
    loading: false,
    refetch: vi.fn(),
    setFolderCounts: vi.fn(),
  })
  vi.mocked(useLiveFolder).mockReturnValue({ status: null, reconnecting: false })
  vi.mocked(useSendMessage).mockReturnValue({
    status: 'idle',
    result: null,
    error: null,
    send: vi.fn(),
    reset: vi.fn(),
  })
})

async function openReplyToFirstMessage() {
  render(<App />)
  fireEvent.click(await screen.findByRole('button', { name: 'Open message 1' }))
  fireEvent.click(screen.getByRole('button', { name: 'Reply' }))
  expect(screen.getByLabelText('Subject')).toHaveValue('Re: 1')
}

describe('App compose draft guard', () => {
  it('asks before opening another message over a typed draft; Keep editing keeps it', async () => {
    await openReplyToFirstMessage()
    fireEvent.change(screen.getByLabelText('Message'), { target: { value: 'typed text' } })

    fireEvent.click(screen.getByRole('button', { name: 'Open message 2' }))

    const dialog = await screen.findByRole('alertdialog', { name: 'Discard draft?' })
    expect(dialog).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: 'Keep editing' }))

    await waitFor(() => expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument())
    expect(screen.getByLabelText('Message')).toHaveValue('typed text')
    expect(screen.getByRole('article', { name: 'Message 1' })).toBeInTheDocument()
    expect(screen.queryByRole('article', { name: 'Message 2' })).not.toBeInTheDocument()
  })

  it('Discard closes the draft and opens the other message', async () => {
    await openReplyToFirstMessage()
    fireEvent.change(screen.getByLabelText('Message'), { target: { value: 'typed text' } })

    fireEvent.click(screen.getByRole('button', { name: 'Open message 2' }))
    await screen.findByRole('alertdialog', { name: 'Discard draft?' })
    fireEvent.click(screen.getByRole('button', { name: 'Discard' }))

    await waitFor(() => expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument())
    expect(screen.getByRole('article', { name: 'Message 2' })).toBeInTheDocument()
    expect(screen.queryByLabelText('Message')).not.toBeInTheDocument()
  })

  it('asks before opening another folder over a typed draft', async () => {
    await openReplyToFirstMessage()
    fireEvent.change(screen.getByLabelText('To'), { target: { value: 'carol@example.com' } })

    fireEvent.click(screen.getByRole('button', { name: 'Folder Work' }))

    expect(await screen.findByRole('alertdialog', { name: 'Discard draft?' })).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Discard' }))

    expect(await screen.findByRole('list', { name: 'List Work' })).toBeInTheDocument()
    expect(screen.queryByLabelText('To')).not.toBeInTheDocument()
  })

  it('closes an unchanged draft without asking', async () => {
    await openReplyToFirstMessage()

    fireEvent.click(screen.getByRole('button', { name: 'Open message 2' }))

    expect(screen.getByRole('article', { name: 'Message 2' })).toBeInTheDocument()
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
    expect(screen.queryByLabelText('Subject')).not.toBeInTheDocument()
  })

  it('Forward right after Reply shows the forward', async () => {
    await openReplyToFirstMessage()

    fireEvent.click(screen.getByRole('button', { name: 'Forward' }))

    expect(screen.getByLabelText('Subject')).toHaveValue('Fwd: 1')
    expect(screen.getByLabelText('To')).toHaveValue('')
  })

  it('shows the account address as From', async () => {
    await openReplyToFirstMessage()

    expect(screen.getByLabelText('From')).toHaveValue('alice@example.com')
    expect(screen.getByLabelText('From')).toHaveAttribute('readonly')
  })
})
