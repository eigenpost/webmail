/** The conversation view. */
import { act, render, screen, fireEvent, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createRef, type ComponentProps, type RefObject, type ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ConversationView } from '@/components/conversation-view'
import type { MessageViewHandle } from '@/components/message-view'
import { NotifyProvider } from '@eigenpost/ui/components/notice-host'
import { PreferencesContext } from '@/context/preferences-context'
import { TrustedSendersProvider } from '@/context/trusted-senders-provider'
import type { ConversationMember, Folder, MessageStructure } from '@eigenpost/api/types'
import type { Preferences } from '@/lib/preferences'
import { installMatchMedia, type MatchMediaControl } from '@/test-utils/match-media'

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return {
    ...actual,
    fetchConversation: vi.fn(),
    fetchStructure: vi.fn(),
    fetchMessagePart: vi.fn(),
    setMessageFlags: vi.fn(),
    bulkMessageAction: vi.fn(),
    listTrustedSenders: vi.fn(),
  }
})

import { bulkMessageAction, fetchConversation, fetchMessagePart, fetchStructure, listTrustedSenders, setMessageFlags } from '@/lib/api'

const BOB = { name: 'Bob', mailbox: 'bob', host: 'example.com', email: 'bob@example.com' }
const ALICE = { name: 'Alice', mailbox: 'alice', host: 'example.com', email: 'alice@example.com' }

/** Member `uid` of INBOX (or `folder`), dated `day` October 2026, from Bob unless `from`. */
function member(uid: number, day: number, extra: Partial<ConversationMember> = {}): ConversationMember {
  return {
    folder: 'INBOX',
    uid,
    uidValidity: 7,
    envelope: {
      from: [BOB],
      to: [ALICE],
      subject: uid === 1 ? 'Plan' : 'Re: Plan',
      date: `2026-10-${String(day).padStart(2, '0')}T10:00:00Z`,
    },
    flags: ['\\Seen'],
    snippet: `Snippet ${uid}`,
    hasAttachments: false,
    messageId: `<m${uid}@example.com>`,
    inReplyTo: '',
    ...extra,
  }
}

/** Text bodies by `folder:uid`; a member without one says `Body {uid}`. */
let bodies = new Map<string, string>()

function serve(members: ConversationMember[]) {
  vi.mocked(fetchConversation).mockResolvedValue({ members })
  vi.mocked(fetchStructure).mockImplementation((_account, folder, uid) => {
    const found = members.find((m) => m.folder === folder && m.uid === uid)
    const structure: MessageStructure = {
      headers: {
        from: 'Bob <bob@example.com>',
        to: 'Alice <alice@example.com>',
        subject: found?.envelope.subject,
        date: found?.envelope.date,
        messageId: found?.messageId,
        inReplyTo: found?.inReplyTo,
      },
      size: 100,
      text: '1',
      parts: [{ path: '1', type: 'text/plain', charset: 'utf-8', size: 10, role: 'text' }],
    }
    return Promise.resolve(structure)
  })
  vi.mocked(fetchMessagePart).mockImplementation((_account, folder, uid) =>
    Promise.resolve({
      bytes: new TextEncoder().encode(bodies.get(`${folder}:${uid}`) ?? `Body ${uid}`),
      contentType: 'text/plain; charset=utf-8',
    }),
  )
}

const folders: Folder[] = ['INBOX', 'Archive', 'Sent', 'Trash'].map((name) => ({
  name,
  delimiter: '/',
  attributes: [],
  uidValidity: 1,
  exists: 0,
  unseen: 0,
  uidNext: 1,
}))

function renderView(props: Partial<ComponentProps<typeof ConversationView>> = {}, preferences: Preferences = {}) {
  const value = { preferences, setPreference: vi.fn(), resetLayout: vi.fn(), setFolderOrder: vi.fn(), setNotifyFolders: vi.fn() }
  function Providers({ children }: { children: ReactNode }) {
    return (
      <PreferencesContext value={value}>
        <NotifyProvider>
          <TrustedSendersProvider>{children}</TrustedSendersProvider>
        </NotifyProvider>
      </PreferencesContext>
    )
  }
  return render(
    <ConversationView
      accountId="test"
      folder="INBOX"
      anchor={{ folder: 'INBOX', uid: 3, uidValidity: 7 }}
      refreshKey={0}
      specialFolders={{ trash: 'Trash', archive: 'Archive' }}
      folders={folders}
      ownAddresses={['alice@example.com']}
      {...props}
    />,
    { wrapper: Providers },
  )
}

/** The messages in order: `open` for an open message, `closed:{snippet}` for a folded line. */
function cards(): string[] {
  const list = document.querySelector('ol')
  if (list === null) return []
  return Array.from(list.children).map((item) => {
    const article = item.querySelector('article')
    if (article) return 'open'
    const button = item.querySelector('button')
    if (button?.getAttribute('aria-expanded') === 'false') return `closed:${item.textContent?.match(/Snippet \d+/)?.[0] ?? ''}`
    // What is read out: its name, not the count drawn where the avatar would be.
    return `other:${button?.getAttribute('aria-label') ?? ''}`
  })
}

/** The header toggle of the open message in list item `n` (1-based). */
const openToggle = (n: number) =>
  document.querySelector(`ol > li:nth-child(${n}) article button[aria-expanded="true"]`) as HTMLButtonElement

/** The folded line showing `snippet`. */
const collapsed = (snippet: string) => screen.getByText(snippet).closest('button') as HTMLButtonElement

/** Three members: 1 read, 2 unread, 3 read (the newest). */
const thread = () => [member(1, 1), member(2, 2, { flags: [] }), member(3, 3)]

let media: MatchMediaControl

beforeEach(() => {
  media = installMatchMedia(1280)
  bodies = new Map()
  vi.mocked(setMessageFlags).mockReset().mockResolvedValue(undefined)
  vi.mocked(bulkMessageAction).mockReset()
  vi.mocked(listTrustedSenders).mockReset().mockResolvedValue([])
  vi.mocked(fetchConversation).mockReset()
})

afterEach(() => {
  vi.useRealTimers()
  media.restore()
})

describe('ConversationView messages', () => {
  it('shows the messages newest first, the newest and the unread open, under the base subject', async () => {
    serve(thread())
    renderView()

    await waitFor(() => expect(cards()).toEqual(['open', 'open', 'closed:Snippet 1']))
    expect(screen.getByRole('heading', { level: 1, name: 'Plan' })).toBeInTheDocument()
    expect(fetchConversation).toHaveBeenCalledWith('test', 'INBOX', 3, 7)
    // A folded message fetches nothing.
    await screen.findByText('Body 3')
    await screen.findByText('Body 2')
    expect(vi.mocked(fetchStructure).mock.calls.map((call) => call[2]).sort()).toEqual([2, 3])
  })

  it('a folded message is its header line: sender, preview, date, as a button', async () => {
    serve([member(1, 1, { envelope: { ...member(1, 1).envelope, from: [ALICE] } }), member(2, 2)])
    renderView({ anchor: { folder: 'INBOX', uid: 2, uidValidity: 7 } })

    const card = await waitFor(() => collapsed('Snippet 1'))
    expect(card).toHaveAttribute('aria-expanded', 'false')
    expect(within(card).getByText('me')).toBeInTheDocument()
    expect(card.querySelector('time')).toHaveAttribute('dateTime', '2026-10-01T10:00:00Z')
  })

  it('Enter opens a focused message and Space on its header folds it again; its date does not', async () => {
    serve(thread())
    const user = userEvent.setup()
    renderView()
    await waitFor(() => expect(cards()).toHaveLength(3))

    collapsed('Snippet 1').focus()
    await user.keyboard('{Enter}')
    await waitFor(() => expect(cards()).toEqual(['open', 'open', 'open']))
    expect(await screen.findByText('Body 1')).toBeInTheDocument()

    // The header's own parts keep their clicks: the date never folds the message.
    fireEvent.click(document.querySelector('ol > li:nth-child(3) article time') as HTMLElement)
    expect(cards()).toEqual(['open', 'open', 'open'])

    openToggle(3).focus()
    await user.keyboard(' ')
    await waitFor(() => expect(cards()).toEqual(['open', 'open', 'closed:Snippet 1']))
  })

  it('Expand all opens every message, then Collapse all folds all but the newest', async () => {
    serve(thread())
    renderView()
    await waitFor(() => expect(cards()).toHaveLength(3))
    expect(screen.queryByRole('button', { name: 'Collapse all' })).not.toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: 'Expand all' }))
    expect(cards()).toEqual(['open', 'open', 'open'])
    expect(screen.queryByRole('button', { name: 'Expand all' })).not.toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: 'Collapse all' }))
    expect(cards()).toEqual(['open', 'closed:Snippet 2', 'closed:Snippet 1'])
    expect(screen.getByRole('button', { name: 'Expand all' })).toBeInTheDocument()
  })

  it('a single message offers neither Expand all nor Collapse all', async () => {
    serve([member(3, 3)])
    renderView()
    await waitFor(() => expect(cards()).toEqual(['open']))
    expect(screen.queryByRole('button', { name: /^(Expand|Collapse) all$/ })).not.toBeInTheDocument()
  })

  it('past four messages, those between the second and the last fold into "N earlier messages"', async () => {
    const many = Array.from({ length: 45 }, (_, i) => member(i + 1, 1))
    serve(many)
    renderView({ anchor: { folder: 'INBOX', uid: 45, uidValidity: 7 } })

    await waitFor(() => expect(cards()).toEqual(['open', 'closed:Snippet 44', 'other:42 earlier messages', 'closed:Snippet 1']))

    fireEvent.click(screen.getByRole('button', { name: '42 earlier messages' }))
    expect(cards()).toHaveLength(45)
    expect(cards()[2]).toBe('closed:Snippet 43')
  })

  it('four messages fold nothing', async () => {
    serve(Array.from({ length: 4 }, (_, i) => member(i + 1, 1)))
    renderView({ anchor: { folder: 'INBOX', uid: 4, uidValidity: 7 } })
    await waitFor(() => expect(cards()).toEqual(['open', 'closed:Snippet 3', 'closed:Snippet 2', 'closed:Snippet 1']))
    expect(screen.queryByRole('button', { name: /earlier messages?$/ })).not.toBeInTheDocument()
  })

  it('folds only runs of folded messages, split by an open one', async () => {
    // 13 the newest, 12 the second, 11–7 folded (fold), 6 unread (open), 5–2 folded (fold), 1 the last.
    serve(Array.from({ length: 13 }, (_, i) => member(i + 1, 1, i + 1 === 6 ? { flags: [] } : {})))
    renderView({ anchor: { folder: 'INBOX', uid: 13, uidValidity: 7 } })
    await waitFor(() =>
      expect(cards()).toEqual([
        'open',
        'closed:Snippet 12',
        'other:5 earlier messages',
        'open',
        'other:4 earlier messages',
        'closed:Snippet 1',
      ]),
    )

    // Pressed, the messages show folded and the first of them takes focus.
    fireEvent.click(screen.getByRole('button', { name: '5 earlier messages' }))
    expect(cards().slice(2, 7)).toEqual(['closed:Snippet 11', 'closed:Snippet 10', 'closed:Snippet 9', 'closed:Snippet 8', 'closed:Snippet 7'])
    await waitFor(() => expect(collapsed('Snippet 11')).toHaveFocus())

    // A message folded by hand stays, even where it joins a run of folded ones.
    fireEvent.click(openToggle(8))
    expect(cards()[7]).toBe('closed:Snippet 6')
    await waitFor(() => expect(collapsed('Snippet 6')).toHaveFocus())

    // Collapse all folds the earlier ones again.
    fireEvent.click(screen.getByRole('button', { name: 'Expand all' }))
    fireEvent.click(screen.getByRole('button', { name: 'Collapse all' }))
    expect(cards()).toEqual(['open', 'closed:Snippet 12', 'other:10 earlier messages', 'closed:Snippet 1'])
  })

  it('keeps focus on the toggle as a message opens and folds', async () => {
    serve(thread())
    const user = userEvent.setup()
    renderView()
    await waitFor(() => expect(cards()).toHaveLength(3))

    collapsed('Snippet 1').focus()
    await user.keyboard('{Enter}')
    await waitFor(() => expect(cards()).toEqual(['open', 'open', 'open']))
    expect(openToggle(3)).toHaveFocus()

    await user.keyboard(' ')
    await waitFor(() => expect(cards()).toEqual(['open', 'open', 'closed:Snippet 1']))
    expect(collapsed('Snippet 1')).toHaveFocus()
  })

  it('on opening, scrolls the first unread message to the top, once', async () => {
    serve([member(1, 1), member(2, 2), member(3, 3, { flags: [] }), member(4, 4)])
    // Each message 100 px below the last; the scroller's top at 0.
    const rect = vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (this: HTMLElement) {
      const items = this.parentElement?.tagName === 'OL' ? Array.from(this.parentElement.children) : []
      const top = Math.max(0, items.indexOf(this)) * 100
      return { top, bottom: top + 100, left: 0, right: 0, width: 0, height: 100, x: 0, y: top, toJSON: () => ({}) }
    })
    const { rerender } = renderView({ anchor: { folder: 'INBOX', uid: 4, uidValidity: 7 } })
    await waitFor(() => expect(cards()).toEqual(['open', 'open', 'closed:Snippet 2', 'closed:Snippet 1']))
    const scroller = document.querySelector('ol')?.parentElement as HTMLElement
    await waitFor(() => expect(scroller.scrollTop).toBe(100))

    // A refresh doesn't scroll again.
    scroller.scrollTop = 0
    rerender(
      <ConversationView
        accountId="test"
        folder="INBOX"
        anchor={{ folder: 'INBOX', uid: 4, uidValidity: 7 }}
        refreshKey={1}
        specialFolders={{ trash: 'Trash', archive: 'Archive' }}
        folders={folders}
        ownAddresses={['alice@example.com']}
      />,
    )
    await waitFor(() => expect(fetchConversation).toHaveBeenCalledTimes(2))
    await act(async () => {})
    expect(scroller.scrollTop).toBe(0)
    rect.mockRestore()
  })

  it('names the message list by the subject and each open message by its sender and date', async () => {
    serve([member(1, 1), member(2, 2, { envelope: { ...member(2, 2).envelope, from: [ALICE] } })])
    renderView({ anchor: { folder: 'INBOX', uid: 2, uidValidity: 7 } })
    expect(await screen.findByRole('list', { name: 'Plan' })).toBeInTheDocument()
    const card = await screen.findByRole('article', { name: /^me, / })
    // The header names an own message `me` too, the address on hover.
    expect(within(card).getByTitle('Alice <alice@example.com>')).toHaveTextContent('me')
  })

  it("a folded message's preview stops where its trailing quote starts", async () => {
    serve([member(1, 1, { snippet: 'Works for me. On Mon, Bob <bob@example.com> wrote: > Lunch?' }), member(2, 2)])
    renderView({ anchor: { folder: 'INBOX', uid: 2, uidValidity: 7 } })
    expect(await screen.findByText('Works for me.')).toBeInTheDocument()
    expect(screen.queryByText(/Lunch\?/)).not.toBeInTheDocument()
  })
})

describe('ConversationView from the local cache', () => {
  const envelope = member(3, 3).envelope

  it('shows the anchor from its row before the lookup answers', async () => {
    serve(thread())
    vi.mocked(fetchConversation).mockReturnValue(new Promise(() => {}))
    renderView({ envelope })
    expect(cards()).toEqual(['open'])
    expect(await screen.findByText('Body 3')).toBeInTheDocument()
  })

  it('the members join around the anchor once the lookup answers', async () => {
    serve(thread())
    renderView({ envelope })
    expect(cards()).toEqual(['open'])
    await waitFor(() => expect(document.querySelector('ol')?.children).toHaveLength(3))
  })

  it('without a row waits for the lookup', () => {
    serve(thread())
    vi.mocked(fetchConversation).mockReturnValue(new Promise(() => {}))
    renderView()
    expect(cards()).toEqual([])
  })
})

describe('ConversationView repeated quotes', () => {
  const REPLY = 'Sure, Thursday.\n\nOn Mon, Bob wrote:\n> Thursday works?'

  it("hides a reply's trailing quote when its parent is in the conversation", async () => {
    bodies.set('INBOX:3', REPLY)
    serve([member(1, 1), member(3, 3, { inReplyTo: '<m1@example.com>' })])
    renderView()

    const toggle = await screen.findByRole('button', { name: 'Show quoted text' })
    expect(toggle).toHaveTextContent('•••')
    expect(screen.getByText('Sure, Thursday.')).toBeInTheDocument()
    expect(screen.queryByText(/Thursday works\?/)).not.toBeInTheDocument()

    fireEvent.click(toggle)
    expect(screen.getByText(/Thursday works\?/)).toBeInTheDocument()
    // Pressed while the quote shows.
    expect(screen.getByRole('button', { name: 'Hide quoted text' })).toHaveAttribute('aria-expanded', 'true')
    fireEvent.click(screen.getByRole('button', { name: 'Hide quoted text' }))
    expect(screen.queryByText(/Thursday works\?/)).not.toBeInTheDocument()
  })

  it('keeps the quote when the parent is not in the conversation', async () => {
    bodies.set('INBOX:3', REPLY)
    serve([member(1, 1), member(3, 3, { inReplyTo: '<elsewhere@example.org>' })])
    renderView()

    expect(await screen.findByText(/Thursday works\?/)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Show quoted text' })).not.toBeInTheDocument()
  })
})

describe('ConversationView marking read per message', () => {
  it('"When opened" marks each open unread message read as it loads, and the list follows', async () => {
    serve(thread())
    const onStateChanged = vi.fn()
    renderView({ onStateChanged }, { markRead: 'open' })

    await waitFor(() => expect(setMessageFlags).toHaveBeenCalledWith('test', 'INBOX', 2, ['\\Seen'], [], 7))
    expect(setMessageFlags).toHaveBeenCalledTimes(1)
    await waitFor(() => expect(onStateChanged).toHaveBeenCalledWith(['INBOX:1', 'INBOX:2', 'INBOX:3'], { unread: false }))
  })

  it('"After 3 seconds" waits, and folding the message first keeps it unread', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    serve([member(1, 1, { flags: [] }), member(2, 2, { flags: [] }), member(3, 3)])
    renderView({}, { markRead: 'delay' })
    await screen.findByText('Body 1')
    await screen.findByText('Body 2')

    // Fold message 1 (the last) before its 3 s are up.
    fireEvent.click(openToggle(3))
    expect(setMessageFlags).not.toHaveBeenCalled()

    await act(async () => {
      await vi.advanceTimersByTimeAsync(3000)
    })
    await waitFor(() => expect(setMessageFlags).toHaveBeenCalledWith('test', 'INBOX', 2, ['\\Seen'], [], 7))
    expect(setMessageFlags).toHaveBeenCalledTimes(1)
  })

  it('"Manually" never marks', async () => {
    serve(thread())
    renderView({}, { markRead: 'manual' })
    await screen.findByText('Body 2')
    await act(async () => {})
    expect(setMessageFlags).not.toHaveBeenCalled()
  })

  it('opening a read message marks nothing', async () => {
    serve(thread())
    renderView({}, { markRead: 'open' })
    await waitFor(() => expect(setMessageFlags).toHaveBeenCalledTimes(1))
    fireEvent.click(collapsed('Snippet 1'))
    await screen.findByText('Body 1')
    expect(setMessageFlags).toHaveBeenCalledTimes(1)
  })
})

describe('ConversationView keys and actions', () => {
  it('R, A and F act on the chosen open message, else the newest', async () => {
    serve(thread())
    const onReply = vi.fn()
    const ref = createRef<MessageViewHandle>()
    renderView({ ref, onReply })
    await screen.findByText('Body 3')
    await screen.findByText('Body 2')

    act(() => ref.current?.reply())
    await waitFor(() => expect(onReply).toHaveBeenCalledTimes(1))
    expect(onReply.mock.calls[0][0]).toMatchObject({ origin: { folder: 'INBOX', uid: 3, action: 'reply' } })

    // The middle message chosen (a press in it): R, A and F answer it while it is open.
    fireEvent.pointerDown(document.querySelector('ol > li:nth-child(2) article') as HTMLElement)
    act(() => ref.current?.replyAll())
    await waitFor(() => expect(onReply).toHaveBeenCalledTimes(2))
    expect(onReply.mock.calls[1][0]).toMatchObject({ origin: { uid: 2, action: 'reply' } })

    act(() => ref.current?.forward())
    await waitFor(() => expect(onReply).toHaveBeenCalledTimes(3))
    expect(onReply.mock.calls[2][0]).toMatchObject({ origin: { uid: 2, action: 'forward' } })
  })

  it('Archive moves the members in the folder read; the Sent copy stays', async () => {
    serve([member(1, 1), member(4, 2, { folder: 'Sent', uidValidity: 3 }), member(3, 3)])
    vi.mocked(bulkMessageAction).mockResolvedValue({
      results: [
        { folder: 'INBOX', uid: 1, error: null, newUid: 50, uidValidity: 9 },
        { folder: 'INBOX', uid: 3, error: null, newUid: 51, uidValidity: 9 },
      ],
    })
    const onMoved = vi.fn()
    renderView({ onMoved })
    await waitFor(() => expect(cards()).toHaveLength(3))

    fireEvent.click(screen.getByRole('button', { name: 'Archive' }))

    await waitFor(() => expect(onMoved).toHaveBeenCalledWith(['INBOX:1', 'Sent:4', 'INBOX:3']))
    expect(bulkMessageAction).toHaveBeenCalledWith('test', {
      action: 'move',
      targets: [
        { folder: 'INBOX', uid: 1, uidValidity: 7 },
        { folder: 'INBOX', uid: 3, uidValidity: 7 },
      ],
      destFolder: 'Archive',
    })
  })

  it('Flag takes every member, Sent included', async () => {
    serve([member(1, 1), member(4, 2, { folder: 'Sent', uidValidity: 3 }), member(3, 3)])
    vi.mocked(bulkMessageAction).mockResolvedValue({
      results: [
        { folder: 'INBOX', uid: 1, error: null },
        { folder: 'Sent', uid: 4, error: null },
        { folder: 'INBOX', uid: 3, error: null },
      ],
    })
    const onStateChanged = vi.fn()
    renderView({ onStateChanged })
    await waitFor(() => expect(cards()).toHaveLength(3))

    fireEvent.click(screen.getByRole('button', { name: 'Flag' }))

    await waitFor(() => expect(onStateChanged).toHaveBeenCalledWith(['INBOX:1', 'Sent:4', 'INBOX:3'], { flagged: true }))
    expect(bulkMessageAction).toHaveBeenCalledWith('test', {
      action: 'set_flags',
      targets: [
        { folder: 'INBOX', uid: 1, uidValidity: 7 },
        { folder: 'Sent', uid: 4, uidValidity: 3 },
        { folder: 'INBOX', uid: 3, uidValidity: 7 },
      ],
      add: ['\\Flagged'],
      remove: [],
    })
    expect(screen.getByRole('button', { name: 'Unflag' })).toBeInTheDocument()
  })

  it('Mark as unread hands back to the mailbox once the server took it, to close the conversation', async () => {
    serve([member(1, 1), member(3, 3)])
    vi.mocked(bulkMessageAction).mockResolvedValue({
      results: [
        { folder: 'INBOX', uid: 1, error: null },
        { folder: 'INBOX', uid: 3, error: null },
      ],
    })
    const ref = createRef<MessageViewHandle>()
    const onMarkedUnread = vi.fn()
    renderView({ ref, onMarkedUnread })
    await waitFor(() => expect(cards()).toHaveLength(2))

    act(() => ref.current?.markUnread())

    await waitFor(() => expect(onMarkedUnread).toHaveBeenCalledTimes(1))
    expect(bulkMessageAction).toHaveBeenCalledWith('test', expect.objectContaining({ action: 'set_flags', remove: ['\\Seen'] }))
  })
})

describe('ConversationView Spam / Not spam', () => {
  const withSpam: Folder[] = [
    ...folders,
    { name: 'Bulk', delimiter: '/', attributes: ['\\Junk'], uidValidity: 1, exists: 0, unseen: 0, uidNext: 1 },
  ]

  it('Spam takes the members in the folder read, with Undo that also removes $Junk', async () => {
    serve([member(1, 1), member(4, 2, { folder: 'Sent', uidValidity: 3 }), member(3, 3)])
    vi.mocked(bulkMessageAction)
      .mockResolvedValueOnce({
        results: [
          { folder: 'INBOX', uid: 1, error: null, newUid: 50, uidValidity: 9 },
          { folder: 'INBOX', uid: 3, error: null, newUid: 51, uidValidity: 9 },
        ],
      })
      .mockResolvedValueOnce({
        results: [
          { folder: 'Bulk', uid: 50, error: null, newUid: 60, uidValidity: 7 },
          { folder: 'Bulk', uid: 51, error: null, newUid: 61, uidValidity: 7 },
        ],
      })
      .mockResolvedValueOnce({ results: [] })
    const onMoved = vi.fn()
    const onRestored = vi.fn()
    renderView({ folders: withSpam, onMoved, onRestored })
    await waitFor(() => expect(cards()).toHaveLength(3))

    fireEvent.click(screen.getByRole('button', { name: 'Report spam' }))

    await waitFor(() => expect(onMoved).toHaveBeenCalledWith(['INBOX:1', 'Sent:4', 'INBOX:3']))
    expect(bulkMessageAction).toHaveBeenCalledWith('test', {
      action: 'spam',
      targets: [
        { folder: 'INBOX', uid: 1, uidValidity: 7 },
        { folder: 'INBOX', uid: 3, uidValidity: 7 },
      ],
    })
    expect(screen.getByText('Marked as spam')).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: 'Undo' }))

    await waitFor(() => expect(onRestored).toHaveBeenCalled())
    expect(bulkMessageAction).toHaveBeenCalledWith('test', {
      action: 'move',
      targets: [
        { folder: 'Bulk', uid: 50, uidValidity: 9 },
        { folder: 'Bulk', uid: 51, uidValidity: 9 },
      ],
      destFolder: 'INBOX',
    })
    expect(bulkMessageAction).toHaveBeenLastCalledWith('test', {
      action: 'set_flags',
      targets: [
        { folder: 'INBOX', uid: 60, uidValidity: 7 },
        { folder: 'INBOX', uid: 61, uidValidity: 7 },
      ],
      add: [],
      remove: ['$Junk'],
    })
  })

  it('in Spam it is Not spam, to Inbox', async () => {
    serve([member(1, 1, { folder: 'Bulk' })])
    vi.mocked(bulkMessageAction).mockResolvedValueOnce({
      results: [{ folder: 'Bulk', uid: 1, error: null, newUid: 50, uidValidity: 9 }],
    })
    renderView({ folder: 'Bulk', anchor: { folder: 'Bulk', uid: 1, uidValidity: 7 }, folders: withSpam })
    await waitFor(() => expect(cards()).toHaveLength(1))

    expect(screen.queryByRole('button', { name: 'Report spam' })).not.toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Not spam' }))

    expect(await screen.findByText('Moved to Inbox')).toBeInTheDocument()
    expect(bulkMessageAction).toHaveBeenCalledWith('test', {
      action: 'not_spam',
      targets: [{ folder: 'Bulk', uid: 1, uidValidity: 7 }],
    })
  })

  it('! (through the handle) marks it too; a failed target reports "{n} not moved"', async () => {
    serve([member(1, 1)])
    vi.mocked(bulkMessageAction).mockResolvedValueOnce({
      results: [{ folder: 'INBOX', uid: 1, error: 'Refused by the mail server' }],
    })
    const ref = createRef<MessageViewHandle>()
    renderView({ ref, folders: withSpam, anchor: { folder: 'INBOX', uid: 1, uidValidity: 7 } })
    await waitFor(() => expect(cards()).toHaveLength(1))

    act(() => ref.current?.spam())

    expect(await screen.findByText('1 not moved')).toBeInTheDocument()
  })

  describe('in Spam, on an account with no Inbox', () => {
    const noInbox: Folder[] = withSpam.filter((candidate) => candidate.name !== 'INBOX')

    async function openInSpam(ref?: RefObject<MessageViewHandle | null>) {
      serve([member(1, 1, { folder: 'Bulk' })])
      renderView({ ref, folder: 'Bulk', anchor: { folder: 'Bulk', uid: 1, uidValidity: 7 }, folders: noInbox })
      await waitFor(() => expect(cards()).toHaveLength(1))
    }

    it('shows Not spam disabled, with the reason', async () => {
      await openInSpam()

      const notSpam = screen.getByRole('button', { name: 'Not spam' })
      expect(notSpam).toHaveAttribute('aria-disabled', 'true')
      expect(notSpam).toHaveAttribute('aria-description', 'This account has no Inbox')
      fireEvent.click(notSpam)
      expect(bulkMessageAction).not.toHaveBeenCalled()
    })

    it('! (through the handle) sends no move', async () => {
      const ref = createRef<MessageViewHandle>()
      await openInSpam(ref)

      act(() => ref.current?.spam())

      // Give a request the chance to go out before saying none did.
      await act(async () => {})
      expect(bulkMessageAction).not.toHaveBeenCalled()
    })
  })

  it('without a Spam folder, Report spam is still offered: its first use makes one', async () => {
    serve([member(1, 1)])
    renderView({ anchor: { folder: 'INBOX', uid: 1, uidValidity: 7 } })
    await waitFor(() => expect(cards()).toHaveLength(1))

    expect(screen.getByRole('button', { name: 'Report spam' })).toBeEnabled()
    expect(screen.queryByRole('button', { name: 'Not spam' })).not.toBeInTheDocument()
  })
})

describe('ConversationView bars', () => {
  /** The toolbar's visible buttons, by accessible name. */
  const names = (toolbar: HTMLElement) =>
    within(toolbar)
      .getAllByRole('button')
      .map((button) => button.getAttribute('aria-label') ?? button.textContent ?? '')

  it('puts Unread beside Delete in the top bar on a wide screen', async () => {
    serve(thread())
    renderView()
    await screen.findByText('Body 3')
    const bar = screen.getByRole('toolbar', { name: 'Conversation actions' })
    // A member is unread, so the conversation offers Mark as read.
    expect(names(bar)).toEqual(['Archive', 'Delete', 'Mark as read', 'Flag', 'Report spam', 'More'])
  })

  describe('on a phone', () => {
    beforeEach(() => {
      media.restore()
      media = installMatchMedia(390)
    })

    const bottomBar = () =>
      screen
        .getAllByRole('toolbar', { name: 'Conversation actions' })
        .find((toolbar) => within(toolbar).queryByRole('button', { name: 'Archive' }) !== null) as HTMLElement

    it("keeps Archive, Unread, Reply and More in the thumb's reach, and Delete in More", async () => {
      serve([member(1, 1), member(3, 3)])
      const onReply = vi.fn()
      renderView({ onReply })
      await screen.findByText('Body 3')
      expect(names(bottomBar())).toEqual(['Archive', 'Mark as unread', 'Reply', 'More'])
      expect(within(bottomBar()).getByRole('button', { name: 'Mark as unread' })).toHaveTextContent(/^Unread$/)

      fireEvent.click(within(bottomBar()).getByRole('button', { name: 'Reply' }))
      await waitFor(() => expect(onReply).toHaveBeenCalledTimes(1))
      expect(onReply.mock.calls[0][0]).toMatchObject({ origin: { uid: 3, action: 'reply' } })

      fireEvent.click(within(bottomBar()).getByRole('button', { name: 'More' }))
      const menu = await screen.findByRole('menu')
      expect(within(menu).getAllByRole('menuitem').map((item) => item.textContent)).toEqual(['Delete', 'Move to', 'Flag', 'Mute', 'Report spam'])
    })

    it("headers keep only More, as a single message's; an earlier message's Reply is in its More", async () => {
      serve([member(1, 1, { flags: [] }), member(3, 3)])
      const { unmount } = renderView()
      await screen.findByText('Body 1')
      expect(within(document.querySelector('ol') as HTMLElement).queryAllByRole('button', { name: 'Reply' })).toHaveLength(0)
      const moreItems = async (n: number) => {
        const article = document.querySelector(`ol > li:nth-child(${n}) article`) as HTMLElement
        fireEvent.click(within(article).getByRole('button', { name: 'More' }))
        const items = within(await screen.findByRole('menu')).getAllByRole('menuitem').map((item) => item.textContent)
        fireEvent.keyDown(document.activeElement ?? document.body, { key: 'Escape' })
        await waitFor(() => expect(screen.queryByRole('menu')).not.toBeInTheDocument())
        return items
      }
      // The newest is the bottom bar's Reply; the earlier one answers from its own More.
      expect((await moreItems(1))[0]).toBe('Reply all')
      expect((await moreItems(2))[0]).toBe('Reply')
      unmount()

      serve([member(3, 3)])
      renderView()
      await screen.findByText('Body 3')
      expect(screen.getAllByRole('button', { name: 'Reply' })).toHaveLength(1)
      expect(bottomBar().contains(screen.getByRole('button', { name: 'Reply' }))).toBe(true)
    })
  })
})

describe('ConversationView Mute', () => {
  const muteDone = {
    results: [
      { folder: 'INBOX', uid: 1, error: null },
      { folder: 'Sent', uid: 4, error: null },
      { folder: 'INBOX', uid: 3, error: null },
    ],
  }
  const targets = [
    { folder: 'INBOX', uid: 1, uidValidity: 7 },
    { folder: 'Sent', uid: 4, uidValidity: 3 },
    { folder: 'INBOX', uid: 3, uidValidity: 7 },
  ]
  const mutedMark = () => screen.queryByRole('img', { name: 'Muted' })

  async function openMore() {
    await userEvent.click(within(screen.getByRole('toolbar', { name: 'Conversation actions' })).getByRole('button', { name: 'More' }))
  }

  it('Mute in More marks every member, Sent included; the header shows it and Undo takes it off', async () => {
    serve([member(1, 1), member(4, 2, { folder: 'Sent', uidValidity: 3 }), member(3, 3)])
    vi.mocked(bulkMessageAction).mockResolvedValue(muteDone)
    const onStateChanged = vi.fn()
    renderView({ onStateChanged })
    await waitFor(() => expect(cards()).toHaveLength(3))
    expect(mutedMark()).not.toBeInTheDocument()

    await openMore()
    await userEvent.click(await screen.findByRole('menuitem', { name: 'Mute' }))

    await waitFor(() => expect(mutedMark()).toBeInTheDocument())
    expect(bulkMessageAction).toHaveBeenCalledWith('test', { action: 'set_flags', targets, add: ['$Muted'], remove: [] })
    expect(onStateChanged).toHaveBeenCalledWith(['INBOX:1', 'Sent:4', 'INBOX:3'], { muted: true })
    expect(await screen.findByText('Muted', { selector: ':not([role=img])' })).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: 'Undo' }))

    await waitFor(() => expect(mutedMark()).not.toBeInTheDocument())
    expect(bulkMessageAction).toHaveBeenLastCalledWith('test', { action: 'set_flags', targets, add: [], remove: ['$Muted'] })
  })

  it('a member muted in lower case counts as muted, so More offers Unmute', async () => {
    serve([member(1, 1), member(3, 3, { flags: ['\\Seen', '$muted'] })])
    vi.mocked(bulkMessageAction).mockResolvedValue({
      results: [
        { folder: 'INBOX', uid: 1, error: null },
        { folder: 'INBOX', uid: 3, error: null },
      ],
    })
    renderView()
    await waitFor(() => expect(cards()).toHaveLength(2))
    expect(mutedMark()).toBeInTheDocument()

    await openMore()
    await userEvent.click(await screen.findByRole('menuitem', { name: 'Unmute' }))

    expect(await screen.findByText('Unmuted')).toBeInTheDocument()
    expect(bulkMessageAction).toHaveBeenCalledWith('test', expect.objectContaining({ add: [], remove: ['$Muted'] }))
    await waitFor(() => expect(mutedMark()).not.toBeInTheDocument())
  })

  it('M (through the handle) toggles it', async () => {
    serve([member(1, 1), member(4, 2, { folder: 'Sent', uidValidity: 3 }), member(3, 3)])
    vi.mocked(bulkMessageAction).mockResolvedValue(muteDone)
    const ref = createRef<MessageViewHandle>()
    renderView({ ref })
    await waitFor(() => expect(cards()).toHaveLength(3))

    act(() => ref.current?.toggleMute())

    await waitFor(() => expect(mutedMark()).toBeInTheDocument())
    expect(bulkMessageAction).toHaveBeenCalledWith('test', { action: 'set_flags', targets, add: ['$Muted'], remove: [] })
  })

  describe('in a folder that keeps no keywords', () => {
    const noKeywords = folders.map((candidate) => ({ ...candidate, keywords: false }))

    it('shows Mute disabled with the reason, and M sends nothing', async () => {
      serve([member(1, 1), member(3, 3)])
      const ref = createRef<MessageViewHandle>()
      renderView({ ref, folders: noKeywords })
      await waitFor(() => expect(cards()).toHaveLength(2))

      await openMore()
      const item = await screen.findByRole('menuitem', { name: /Mute/ })
      expect(item).toHaveAttribute('aria-disabled', 'true')
      expect(item).toHaveTextContent('Not supported by this mail server')

      act(() => ref.current?.toggleMute())
      await act(async () => {})
      expect(bulkMessageAction).not.toHaveBeenCalled()
    })
  })
})

describe('ConversationView Send and archive', () => {
  it('a reply from a conversation outside Archive carries it, for Send and archive', async () => {
    serve([member(1, 1), member(4, 2, { folder: 'Sent', uidValidity: 3 }), member(3, 3)])
    const onReply = vi.fn()
    const ref = createRef<MessageViewHandle>()
    renderView({ ref, onReply })
    await waitFor(() => expect(cards()).toHaveLength(3))
    await screen.findByText('Body 3')

    act(() => ref.current?.reply())

    await waitFor(() => expect(onReply).toHaveBeenCalledTimes(1))
    expect(onReply.mock.calls[0][0].conversation).toEqual({
      accountId: 'test',
      folder: 'INBOX',
      members: [
        { folder: 'INBOX', uid: 1, uidValidity: 7 },
        { folder: 'Sent', uid: 4, uidValidity: 3 },
        { folder: 'INBOX', uid: 3, uidValidity: 7 },
      ],
    })
  })

  it('a reply from Archive carries none: there is nowhere further to file it', async () => {
    serve([member(1, 1, { folder: 'Archive' }), member(3, 3, { folder: 'Archive' })])
    const onReply = vi.fn()
    const ref = createRef<MessageViewHandle>()
    renderView({ ref, onReply, folder: 'Archive', anchor: { folder: 'Archive', uid: 3, uidValidity: 7 } })
    await waitFor(() => expect(cards()).toHaveLength(2))
    await screen.findByText('Body 3')

    act(() => ref.current?.forward())

    await waitFor(() => expect(onReply).toHaveBeenCalledTimes(1))
    expect(onReply.mock.calls[0][0]).toMatchObject({ origin: { folder: 'Archive', uid: 3, action: 'forward' } })
    expect(onReply.mock.calls[0][0].conversation).toBeUndefined()
  })
})

describe('ConversationView the moment it paints', () => {
  // A key or click can land right after a render commits, before React runs that render's
  // effects. Each test acts from a MutationObserver, which runs in exactly that gap.

  /** Calls `run` once, the first time `ready` holds after a change to the page. */
  function onceShown(ready: () => boolean, run: () => void) {
    const observer = new MutationObserver(() => {
      if (!ready()) return
      observer.disconnect()
      run()
    })
    observer.observe(document.body, { childList: true, subtree: true, characterData: true, attributes: true })
    return observer
  }

  let observers: MutationObserver[] = []
  afterEach(() => {
    // An observer that never fired would act in the next test.
    observers.forEach((observer) => observer.disconnect())
    observers = []
  })

  it('M as the members show mutes them on screen too', async () => {
    serve([member(1, 1), member(4, 2, { folder: 'Sent', uidValidity: 3 }), member(3, 3)])
    vi.mocked(bulkMessageAction).mockResolvedValue({
      results: [
        { folder: 'INBOX', uid: 1, error: null },
        { folder: 'Sent', uid: 4, error: null },
        { folder: 'INBOX', uid: 3, error: null },
      ],
    })
    const ref = createRef<MessageViewHandle>()
    const onStateChanged = vi.fn()
    observers.push(onceShown(() => cards().length === 3, () => ref.current?.toggleMute()))
    renderView({ ref, onStateChanged })

    expect(await screen.findByRole('img', { name: 'Muted' })).toBeInTheDocument()
    expect(onStateChanged).toHaveBeenCalledWith(['INBOX:1', 'Sent:4', 'INBOX:3'], { muted: true })
  })

  it('R as the body shows answers it', async () => {
    serve(thread())
    const onReply = vi.fn()
    const ref = createRef<MessageViewHandle>()
    let answered: boolean | undefined
    observers.push(
      onceShown(
        () => screen.queryByText('Body 3') !== null,
        () => {
          answered = ref.current?.reply()
        },
      ),
    )
    renderView({ ref, onReply })

    await waitFor(() => expect(onReply).toHaveBeenCalledTimes(1))
    expect(answered).toBe(true)
  })

  it('a folded line clicked as the members show opens with focus on its header', async () => {
    serve(thread())
    observers.push(onceShown(() => cards().length === 3, () => fireEvent.click(collapsed('Snippet 1'))))
    renderView()

    await waitFor(() => expect(cards()).toEqual(['open', 'open', 'open']))
    await waitFor(() => expect(openToggle(3)).toHaveFocus())
  })
})
