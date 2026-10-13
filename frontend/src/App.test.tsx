import { forwardRef, useEffect, useImperativeHandle, useState, useSyncExternalStore, type ReactNode } from 'react'
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import App from '@/App'
import type { AppSidebarProps } from '@/components/app-sidebar'
import type { MessageListHandle, MessageListProps } from '@/components/message-list'
import type { MessageViewProps } from '@/components/message-view'
import { useAccountSwitch } from '@/context/account-switch-context'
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
      <SwitchToBob />
      {folders?.map((folder) => (
        <button key={folder.name} type="button" onClick={() => onSelectFolder(folder.name)}>
          {`Folder ${folder.name}`}
        </button>
      ))}
    </nav>
  ),
}))
vi.mock('@/components/message-list', () => ({
  MessageList: forwardRef<MessageListHandle, MessageListProps>(function MessageList(
    { accountId, folder, onSelectMessage, onMessagesChanged },
    ref,
  ) {
    const [rows, setRows] = useState(messages)
    // Stands in for the real list's Undo banner after an archive.
    const [undo, setUndo] = useState(false)
    listAccountIds.push(accountId)
    useEffect(() => onMessagesChanged?.(rows), [rows, onMessagesChanged])
    useImperativeHandle(ref, () => ({
      removeMessage: (uid) => {
        const index = rows.findIndex((row) => row.uid === uid)
        if (index === -1) return null
        setRows(rows.filter((row) => row.uid !== uid))
        return rows[index + 1] ?? rows[index - 1] ?? null
      },
      markRead: () => {},
      markUnread: () => {},
      applyLive: {
        insert: () => {},
        previews: () => {},
        remove: (uids) => setRows((prev) => prev.filter((row) => !uids.includes(row.uid))),
        flags: () => {},
        reload: () => {},
      },
    }))
    return (
      <>
        <ul aria-label={`List ${folder}`}>
          {rows.map((message) => (
            <li key={message.uid}>
              <button type="button" onClick={() => onSelectMessage(message)}>
                {`Open ${message.envelope.subject}`}
              </button>
            </li>
          ))}
        </ul>
        <button type="button" onClick={() => setUndo(true)}>
          Archive
        </button>
        {undo && <button type="button">Undo</button>}
      </>
    )
  }),
}))
vi.mock('@/components/message-view', () => ({
  MessageView: (props: MessageViewProps) => <FakeMessageView {...props} />,
}))

// Loads the body through `fetchBody` with no cancellation of its own, like a request
// that is still in flight when the account changes.
function FakeMessageView({ accountId, uid, gone, onReply, onMoveStart, onMessageMoved, onBackToList }: MessageViewProps) {
  const [body, setBody] = useState<string | null>(null)
  useEffect(() => {
    if (uid === null) return
    void fetchBody(accountId, uid).then(setBody)
  }, [accountId, uid])
  if (uid === null) return null
  if (gone) return <p>Gone</p>
  return (
    <article aria-label={`Message ${uid}`}>
      {body && <p>{body}</p>}
      <button type="button" onClick={() => onReply?.({ to: 'bob@example.com', subject: `Re: ${uid}`, body: '> hi' })}>
        Reply
      </button>
      <button type="button" onClick={() => onReply?.({ subject: `Fwd: ${uid}`, body: '> hi' })}>
        Forward
      </button>
      <button
        type="button"
        onClick={() => {
          onMoveStart?.(uid)
          void pendingMove.promise.then(() => onMessageMoved?.(uid))
        }}
      >
        Delete
      </button>
      <button type="button" onClick={onBackToList}>
        Back
      </button>
    </article>
  )
}

function SwitchToBob() {
  const { requestAccountSwitch } = useAccountSwitch()
  return (
    <button type="button" onClick={() => requestAccountSwitch('acct-2')}>
      Switch to acct-2
    </button>
  )
}

let fetchBody = vi.fn((accountId: string, uid: number) => Promise.resolve(`Body ${accountId} ${uid}`))
// The accountId of every MessageList render, in order.
let listAccountIds: string[] = []

// The reading pane's Delete resolves when the test calls `pendingMove.resolve()`.
let pendingMove = deferred()

function deferred() {
  let resolve: () => void = () => {}
  const promise = new Promise<void>((done) => {
    resolve = done
  })
  return { promise, resolve }
}

import { useAccounts } from '@/hooks/use-accounts'
import { useFolders } from '@/hooks/use-folders'
import { useLiveFolder } from '@/hooks/use-live-folder'
import { useSendMessage } from '@/hooks/use-send-message'
import { useSession } from '@/hooks/use-session'
import { setMessageFlags } from '@/lib/api'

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

const messages = [makeMessage(1), makeMessage(2), makeMessage(3)]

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
  pendingMove = deferred()
  fetchBody = vi.fn((accountId: string, uid: number) => Promise.resolve(`Body ${accountId} ${uid}`))
  listAccountIds = []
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

describe('App reading-pane actions', () => {
  it('an action finishing after another message was opened leaves the selection alone', async () => {
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: 'Open message 1' }))
    fireEvent.click(screen.getByRole('button', { name: 'Delete' }))
    fireEvent.click(screen.getByRole('button', { name: 'Open message 3' }))

    await act(async () => pendingMove.resolve())

    expect(screen.getByRole('article', { name: 'Message 3' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Open message 1' })).not.toBeInTheDocument()
  })

  it('a live removal before the response still moves to the next message', async () => {
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: 'Open message 1' }))
    fireEvent.click(screen.getByRole('button', { name: 'Delete' }))

    const handlers = vi.mocked(useLiveFolder).mock.lastCall?.[2]
    act(() => handlers?.onRemoved?.([1]))
    await act(async () => pendingMove.resolve())

    expect(screen.getByRole('article', { name: 'Message 2' })).toBeInTheDocument()
    expect(screen.queryByText('Gone')).not.toBeInTheDocument()
  })

  it('moving from the docked panel to the full pane keeps the typed draft', async () => {
    await openReplyToFirstMessage()
    fireEvent.change(screen.getByLabelText('Message'), { target: { value: 'typed text' } })

    fireEvent.click(screen.getByRole('button', { name: 'Back' }))

    expect(screen.queryByRole('article')).not.toBeInTheDocument()
    expect(screen.getByLabelText('Message')).toHaveValue('typed text')
    expect(screen.getByLabelText('Subject')).toHaveValue('Re: 1')
  })
})

describe('App auto-mark-read on open', () => {
  function withUnreadMessage2(run: () => Promise<void>) {
    return async () => {
      messages[1].flags = []
      try {
        await run()
      } finally {
        messages[1].flags = ['\\Seen']
      }
    }
  }

  beforeEach(() => {
    vi.mocked(setMessageFlags).mockReset()
    vi.mocked(setMessageFlags).mockResolvedValue(undefined)
    vi.mocked(useFolders).mockReturnValue({
      data: [
        { name: 'INBOX', delimiter: '/', attributes: [], uidValidity: 1, exists: 3, unseen: 1 },
        { name: 'Outbox', delimiter: '/', attributes: ['\\Sent'], uidValidity: 1, exists: 3, unseen: 1 },
      ],
      specialFolders: { trash: null, archive: null },
      error: null,
      loading: false,
      refetch: vi.fn(),
      setFolderCounts: vi.fn(),
    })
  })

  it(
    'marks an unread message read when opened in INBOX',
    withUnreadMessage2(async () => {
      render(<App />)
      fireEvent.click(await screen.findByRole('button', { name: 'Open message 2' }))

      await waitFor(() => expect(setMessageFlags).toHaveBeenCalledWith('acct-1', 'INBOX', 2, ['\\Seen'], []))
    }),
  )

  it(
    'sends no flag request when an unread message is opened in Sent',
    withUnreadMessage2(async () => {
      render(<App />)
      fireEvent.click(await screen.findByRole('button', { name: 'Folder Outbox' }))
      await screen.findByRole('list', { name: 'List Outbox' })
      fireEvent.click(screen.getByRole('button', { name: 'Open message 2' }))

      expect(await screen.findByRole('article', { name: 'Message 2' })).toBeInTheDocument()
      await act(async () => {})
      expect(setMessageFlags).not.toHaveBeenCalled()
    }),
  )
})

describe('App compose resize handle', () => {
  it('is focusable and ArrowUp/ArrowDown change the docked compose height', async () => {
    await openReplyToFirstMessage()
    const handle = screen.getByRole('separator', { name: 'Resize compose panel' })
    expect(handle).toHaveAttribute('tabindex', '0')
    const start = Number(handle.getAttribute('aria-valuenow'))
    expect(handle).toHaveAttribute('aria-valuemin')
    expect(handle).toHaveAttribute('aria-valuemax')

    handle.focus()
    fireEvent.keyDown(handle, { key: 'ArrowUp' })
    expect(Number(handle.getAttribute('aria-valuenow'))).toBeGreaterThan(start)

    fireEvent.keyDown(handle, { key: 'ArrowDown' })
    fireEvent.keyDown(handle, { key: 'ArrowDown' })
    expect(Number(handle.getAttribute('aria-valuenow'))).toBeLessThan(start)
  })
})

describe('App account switch', () => {
  // A session whose active account really changes, so the mailbox re-renders.
  let activeAccountId = 'acct-1'
  const listeners = new Set<() => void>()
  const setActiveAccountId = vi.fn((id: string | null) => {
    activeAccountId = id ?? 'acct-1'
    listeners.forEach((listener) => listener())
  })
  function subscribe(listener: () => void) {
    listeners.add(listener)
    return () => listeners.delete(listener)
  }
  const sessionBase = makeSession()
  function useSwitchableSession(): SessionContextValue {
    const id = useSyncExternalStore(subscribe, () => activeAccountId)
    return { ...sessionBase, activeAccountId: id, setActiveAccountId }
  }

  const foldersA = {
    data: [
      { name: 'INBOX', delimiter: '/', attributes: [], uidValidity: 1, exists: 3, unseen: 0 },
      { name: 'Work', delimiter: '/', attributes: [], uidValidity: 1, exists: 3, unseen: 0 },
    ],
    specialFolders: { trash: null, archive: null },
    error: null,
    loading: false,
    refetch: vi.fn(),
    setFolderCounts: vi.fn(),
  }
  // B has no "Work" folder.
  const foldersB = {
    ...foldersA,
    data: [{ name: 'INBOX', delimiter: '/', attributes: [], uidValidity: 1, exists: 3, unseen: 0 }],
  }

  beforeEach(() => {
    activeAccountId = 'acct-1'
    setActiveAccountId.mockClear()
    vi.mocked(useSession).mockImplementation(useSwitchableSession)
    vi.mocked(useAccounts).mockReturnValue({
      data: [
        { id: 'acct-1', imapUsername: 'alice@example.com', isPrimary: true, credentialStatus: 'ok' },
        { id: 'acct-2', imapUsername: 'bob@example.com', isPrimary: false, credentialStatus: 'ok' },
      ],
      error: null,
      loading: false,
      refetch: vi.fn(),
    })
    vi.mocked(useFolders).mockImplementation((accountId) => (accountId === 'acct-2' ? foldersB : foldersA))
  })

  /** In A: opens Work, opens message 1, archives (Undo showing). */
  async function openWorkMessageInA() {
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: 'Folder Work' }))
    await screen.findByRole('list', { name: 'List Work' })
    fireEvent.click(screen.getByRole('button', { name: 'Open message 1' }))
    expect(await screen.findByText('Body acct-1 1')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Archive' }))
    expect(screen.getByRole('button', { name: 'Undo' })).toBeInTheDocument()
  }

  it("shows B's INBOX with nothing open and no Undo", async () => {
    await openWorkMessageInA()

    fireEvent.click(screen.getByRole('button', { name: 'Switch to acct-2' }))

    expect(await screen.findByRole('list', { name: 'List INBOX' })).toBeInTheDocument()
    expect(listAccountIds.at(-1)).toBe('acct-2')
    expect(screen.queryByRole('list', { name: 'List Work' })).not.toBeInTheDocument()
    expect(screen.queryByRole('article')).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Undo' })).not.toBeInTheDocument()
    expect(vi.mocked(useLiveFolder).mock.lastCall?.slice(0, 2)).toEqual(['acct-2', 'INBOX'])
  })

  it("a late body response for A does not render after the switch", async () => {
    let resolveA: (body: string) => void = () => {}
    fetchBody.mockImplementation((accountId: string, uid: number) =>
      accountId === 'acct-1'
        ? new Promise<string>((resolve) => {
            resolveA = resolve
          })
        : Promise.resolve(`Body ${accountId} ${uid}`),
    )
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: 'Open message 1' }))
    expect(screen.getByRole('article', { name: 'Message 1' })).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: 'Switch to acct-2' }))
    await act(async () => resolveA('Body acct-1 1'))

    expect(screen.queryByText('Body acct-1 1')).not.toBeInTheDocument()
    expect(screen.queryByRole('article')).not.toBeInTheDocument()
  })

  it("A's live stream emitting after the switch changes nothing", async () => {
    await openWorkMessageInA()
    const handlersA = vi.mocked(useLiveFolder).mock.calls.filter(([accountId]) => accountId === 'acct-1').at(-1)?.[2]

    fireEvent.click(screen.getByRole('button', { name: 'Switch to acct-2' }))
    await screen.findByRole('list', { name: 'List INBOX' })
    act(() => {
      handlersA?.onRemoved?.([1, 2])
      handlersA?.onFolderGone?.()
    })

    expect(screen.getByRole('list', { name: 'List INBOX' })).toBeInTheDocument()
    expect(screen.getAllByRole('button', { name: /^Open message/ })).toHaveLength(3)
    expect(screen.queryByRole('status')).not.toBeInTheDocument()
    expect(screen.queryByText('Gone')).not.toBeInTheDocument()
  })

  it('asks "Discard draft?" before switching over a typed draft', async () => {
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: 'New message' }))
    fireEvent.change(screen.getByLabelText('Message'), { target: { value: 'typed text' } })

    fireEvent.click(screen.getByRole('button', { name: 'Switch to acct-2' }))
    expect(await screen.findByRole('alertdialog', { name: 'Discard draft?' })).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Keep editing' }))

    await waitFor(() => expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument())
    expect(setActiveAccountId).not.toHaveBeenCalled()
    expect(screen.getByLabelText('Message')).toHaveValue('typed text')
    expect(screen.getByLabelText('From')).toHaveValue('alice@example.com')

    fireEvent.click(screen.getByRole('button', { name: 'Switch to acct-2' }))
    await screen.findByRole('alertdialog', { name: 'Discard draft?' })
    fireEvent.click(screen.getByRole('button', { name: 'Discard' }))

    await waitFor(() => expect(setActiveAccountId).toHaveBeenCalledWith('acct-2'))
    expect(screen.queryByLabelText('Message')).not.toBeInTheDocument()
    expect(listAccountIds.at(-1)).toBe('acct-2')
  })

  it('switches at once when compose is clean', async () => {
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: 'New message' }))

    fireEvent.click(screen.getByRole('button', { name: 'Switch to acct-2' }))

    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
    expect(setActiveAccountId).toHaveBeenCalledWith('acct-2')
    expect(screen.queryByLabelText('Message')).not.toBeInTheDocument()
  })
})
