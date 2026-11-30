/** The conversation view. */
import { act, render, screen, fireEvent, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createRef, type ComponentProps, type RefObject, type ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ConversationView } from '@/components/conversation-view'
import type { MessageViewHandle } from '@/components/message-view'
import { NotifyProvider } from '@imapio/ui/components/notice-host'
import { PreferencesContext } from '@/context/preferences-context'
import { TrustedSendersProvider } from '@/context/trusted-senders-provider'
import type { ConversationMember, Folder, MessageStructure } from '@imapio/api/types'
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

/** The cards in order: `open` for an expanded card, `closed:{snippet}` for a one-liner. */
function cards(): string[] {
  const list = document.querySelector('ol')
  if (list === null) return []
  return Array.from(list.children).map((item) => {
    const article = item.querySelector('article')
    if (article) return 'open'
    const button = item.querySelector('button')
    if (button?.getAttribute('aria-expanded') === 'false') return `closed:${item.textContent?.match(/Snippet \d+/)?.[0] ?? ''}`
    return `other:${item.textContent}`
  })
}

/** The collapsed card showing `snippet`. */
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

describe('ConversationView cards', () => {
  it('shows the cards oldest first, the newest and the unread expanded, under the base subject', async () => {
    serve(thread())
    renderView()

    await waitFor(() => expect(cards()).toEqual(['closed:Snippet 1', 'open', 'open']))
    expect(screen.getByRole('heading', { level: 1, name: 'Plan' })).toBeInTheDocument()
    expect(fetchConversation).toHaveBeenCalledWith('test', 'INBOX', 3, 7)
    // A collapsed card fetches nothing.
    await screen.findByText('Body 3')
    await screen.findByText('Body 2')
    expect(vi.mocked(fetchStructure).mock.calls.map((call) => call[2]).sort()).toEqual([2, 3])
  })

  it('a collapsed card is one line: sender, preview, date, as a button', async () => {
    serve([member(1, 1, { envelope: { ...member(1, 1).envelope, from: [ALICE] } }), member(2, 2)])
    renderView({ anchor: { folder: 'INBOX', uid: 2, uidValidity: 7 } })

    const card = await waitFor(() => collapsed('Snippet 1'))
    expect(card).toHaveAttribute('aria-expanded', 'false')
    expect(within(card).getByText('me')).toBeInTheDocument()
    expect(card.querySelector('time')).toHaveAttribute('dateTime', '2026-10-01T10:00:00Z')
  })

  it('Enter expands a focused card and Space on its sender line folds it again', async () => {
    serve(thread())
    const user = userEvent.setup()
    renderView()
    await waitFor(() => expect(cards()).toHaveLength(3))

    collapsed('Snippet 1').focus()
    await user.keyboard('{Enter}')
    await waitFor(() => expect(cards()).toEqual(['open', 'open', 'open']))
    expect(await screen.findByText('Body 1')).toBeInTheDocument()

    const senderLine = document.querySelector('ol > li article button[aria-expanded="true"]') as HTMLButtonElement
    senderLine.focus()
    await user.keyboard(' ')
    await waitFor(() => expect(cards()).toEqual(['closed:Snippet 1', 'open', 'open']))
  })

  it('Expand all opens every card, then Collapse all folds all but the newest', async () => {
    serve(thread())
    renderView()
    await waitFor(() => expect(cards()).toHaveLength(3))
    expect(screen.queryByRole('button', { name: 'Collapse all' })).not.toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: 'Expand all' }))
    expect(cards()).toEqual(['open', 'open', 'open'])
    expect(screen.queryByRole('button', { name: 'Expand all' })).not.toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: 'Collapse all' }))
    expect(cards()).toEqual(['closed:Snippet 1', 'closed:Snippet 2', 'open'])
    expect(screen.getByRole('button', { name: 'Expand all' })).toBeInTheDocument()
  })

  it('a single message offers neither Expand all nor Collapse all', async () => {
    serve([member(3, 3)])
    renderView()
    await waitFor(() => expect(cards()).toEqual(['open']))
    expect(screen.queryByRole('button', { name: /^(Expand|Collapse) all$/ })).not.toBeInTheDocument()
  })

  it('past 20 cards shows the newest 20 with Show N earlier above them', async () => {
    const many = Array.from({ length: 45 }, (_, i) => member(i + 1, 1))
    serve(many)
    renderView({ anchor: { folder: 'INBOX', uid: 45, uidValidity: 7 } })

    // The first card shown, the collapsed middle as "N more", the last two.
    await waitFor(() =>
      expect(cards()).toEqual(['other:Show 20 earlier', 'closed:Snippet 26', 'other:17 more', 'closed:Snippet 44', 'open']),
    )

    fireEvent.click(screen.getByRole('button', { name: 'Show 20 earlier' }))
    expect(cards()).toEqual(['other:Show 5 earlier', 'closed:Snippet 6', 'other:37 more', 'closed:Snippet 44', 'open'])

    fireEvent.click(screen.getByRole('button', { name: 'Show 5 earlier' }))
    expect(cards()).toEqual(['closed:Snippet 1', 'other:42 more', 'closed:Snippet 44', 'open'])

    fireEvent.click(screen.getByRole('button', { name: '42 more' }))
    expect(cards()).toHaveLength(45)
    expect(cards()[1]).toBe('closed:Snippet 2')
  })

  it('exactly 20 cards shows them all, the collapsed middle folded', async () => {
    serve(Array.from({ length: 20 }, (_, i) => member(i + 1, 1)))
    renderView({ anchor: { folder: 'INBOX', uid: 20, uidValidity: 7 } })
    await waitFor(() => expect(cards()).toEqual(['closed:Snippet 1', 'other:17 more', 'closed:Snippet 19', 'open']))
    expect(screen.queryByRole('button', { name: /earlier$/ })).not.toBeInTheDocument()
  })

  it('folds only runs of more than 4 collapsed cards, split by an expanded one', async () => {
    // 2–5 collapsed (4: stays), 6 unread (expanded), 7–11 collapsed (5: folds), 12–13 the last two.
    serve(Array.from({ length: 13 }, (_, i) => member(i + 1, 1, i + 1 === 6 ? { flags: [] } : {})))
    renderView({ anchor: { folder: 'INBOX', uid: 13, uidValidity: 7 } })
    await waitFor(() =>
      expect(cards()).toEqual([
        'closed:Snippet 1',
        'closed:Snippet 2',
        'closed:Snippet 3',
        'closed:Snippet 4',
        'closed:Snippet 5',
        'open',
        'other:5 more',
        'closed:Snippet 12',
        'open',
      ]),
    )

    // Pressed, the cards show collapsed and the first of them takes focus.
    fireEvent.click(screen.getByRole('button', { name: '5 more' }))
    expect(cards().slice(6, 11)).toEqual(['closed:Snippet 7', 'closed:Snippet 8', 'closed:Snippet 9', 'closed:Snippet 10', 'closed:Snippet 11'])
    await waitFor(() => expect(collapsed('Snippet 7')).toHaveFocus())

    // A middle card folded by hand stays, even where it joins a run of collapsed cards.
    const middle = document.querySelector('ol > li:nth-child(6) article button[aria-expanded="true"]') as HTMLButtonElement
    fireEvent.click(middle)
    expect(cards()[5]).toBe('closed:Snippet 6')
    await waitFor(() => expect(collapsed('Snippet 6')).toHaveFocus())

    // Collapse all folds the middle again.
    fireEvent.click(screen.getByRole('button', { name: 'Expand all' }))
    fireEvent.click(screen.getByRole('button', { name: 'Collapse all' }))
    expect(cards()).toEqual(['closed:Snippet 1', 'other:10 more', 'closed:Snippet 12', 'open'])
  })

  it('keeps focus on the toggle as a card expands and collapses', async () => {
    serve(thread())
    const user = userEvent.setup()
    renderView()
    await waitFor(() => expect(cards()).toHaveLength(3))

    collapsed('Snippet 1').focus()
    await user.keyboard('{Enter}')
    await waitFor(() => expect(cards()).toEqual(['open', 'open', 'open']))
    const senderLine = document.querySelector('ol > li:first-child article button[aria-expanded="true"]')
    expect(senderLine).toHaveFocus()

    await user.keyboard(' ')
    await waitFor(() => expect(cards()).toEqual(['closed:Snippet 1', 'open', 'open']))
    expect(collapsed('Snippet 1')).toHaveFocus()
  })

  it('on opening, scrolls the first unread card to the top, once', async () => {
    serve([member(1, 1), member(2, 2), member(3, 3, { flags: [] }), member(4, 4)])
    // Each card 100 px below the last; the scroller's top at 0.
    const rect = vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (this: HTMLElement) {
      const items = this.parentElement?.tagName === 'OL' ? Array.from(this.parentElement.children) : []
      const top = Math.max(0, items.indexOf(this)) * 100
      return { top, bottom: top + 100, left: 0, right: 0, width: 0, height: 100, x: 0, y: top, toJSON: () => ({}) }
    })
    const { rerender } = renderView({ anchor: { folder: 'INBOX', uid: 4, uidValidity: 7 } })
    await waitFor(() => expect(cards()).toEqual(['closed:Snippet 1', 'closed:Snippet 2', 'open', 'open']))
    const scroller = document.querySelector('ol')?.parentElement as HTMLElement
    await waitFor(() => expect(scroller.scrollTop).toBe(200))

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

  it('names the card list by the subject and each card by its sender and date', async () => {
    serve([member(1, 1), member(2, 2, { envelope: { ...member(2, 2).envelope, from: [ALICE] } })])
    renderView({ anchor: { folder: 'INBOX', uid: 2, uidValidity: 7 } })
    expect(await screen.findByRole('list', { name: 'Plan' })).toBeInTheDocument()
    const card = await screen.findByRole('article', { name: /^me, / })
    // The header names an own message `me` too, the address on hover.
    expect(within(card).getByTitle('Alice <alice@example.com>')).toHaveTextContent('me')
  })

  it("a collapsed card's preview stops where its trailing quote starts", async () => {
    serve([member(1, 1, { snippet: 'Works for me. On Mon, Bob <bob@example.com> wrote: > Lunch?' }), member(2, 2)])
    renderView({ anchor: { folder: 'INBOX', uid: 2, uidValidity: 7 } })
    expect(await screen.findByText('Works for me.')).toBeInTheDocument()
    expect(screen.queryByText(/Lunch\?/)).not.toBeInTheDocument()
  })
})

describe('ConversationView from the local cache', () => {
  const envelope = member(3, 3).envelope

  it('shows the anchor card from its row before the lookup answers', async () => {
    serve(thread())
    vi.mocked(fetchConversation).mockReturnValue(new Promise(() => {}))
    renderView({ envelope })
    expect(cards()).toEqual(['open'])
    expect(await screen.findByText('Body 3')).toBeInTheDocument()
  })

  it('the members join around the anchor card once the lookup answers', async () => {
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

describe('ConversationView marking read per card', () => {
  it('"When opened" marks each expanded unread card read as it loads, and the list follows', async () => {
    serve(thread())
    const onStateChanged = vi.fn()
    renderView({ onStateChanged }, { markRead: 'open' })

    await waitFor(() => expect(setMessageFlags).toHaveBeenCalledWith('test', 'INBOX', 2, ['\\Seen'], [], 7))
    expect(setMessageFlags).toHaveBeenCalledTimes(1)
    await waitFor(() => expect(onStateChanged).toHaveBeenCalledWith(['INBOX:1', 'INBOX:2', 'INBOX:3'], { unread: false }))
  })

  it('"After 3 seconds" waits, and folding the card first keeps it unread', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    serve([member(1, 1, { flags: [] }), member(2, 2, { flags: [] }), member(3, 3)])
    renderView({}, { markRead: 'delay' })
    await screen.findByText('Body 1')
    await screen.findByText('Body 2')

    // Fold card 1 before its 3 s are up.
    const firstSender = document.querySelector('ol > li article button[aria-expanded="true"]') as HTMLButtonElement
    fireEvent.click(firstSender)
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

  it('expanding a read card marks nothing', async () => {
    serve(thread())
    renderView({}, { markRead: 'open' })
    await waitFor(() => expect(setMessageFlags).toHaveBeenCalledTimes(1))
    fireEvent.click(collapsed('Snippet 1'))
    await screen.findByText('Body 1')
    expect(setMessageFlags).toHaveBeenCalledTimes(1)
  })
})

describe('ConversationView keys and actions', () => {
  it('R, A and F act on the newest expanded card', async () => {
    serve(thread())
    const onReply = vi.fn()
    const ref = createRef<MessageViewHandle>()
    renderView({ ref, onReply })
    await screen.findByText('Body 3')
    await screen.findByText('Body 2')

    act(() => ref.current?.reply())
    await waitFor(() => expect(onReply).toHaveBeenCalledTimes(1))
    expect(onReply.mock.calls[0][0]).toMatchObject({ origin: { folder: 'INBOX', uid: 3, action: 'reply' } })

    // Fold the newest: the unread middle card is now the newest expanded one.
    const senders = document.querySelectorAll<HTMLButtonElement>('ol > li article button[aria-expanded="true"]')
    fireEvent.click(senders[senders.length - 1])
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
      expect(within(menu).getAllByRole('menuitem').map((item) => item.textContent)).toEqual(['Delete', 'Move to', 'Flag', 'Report spam'])
    })

    it('in a thread each message keeps its own Reply; a lone one leaves it to the bar', async () => {
      serve([member(1, 1), member(3, 3)])
      const { unmount } = renderView()
      await screen.findByText('Body 3')
      expect(within(document.querySelector('ol') as HTMLElement).getAllByRole('button', { name: 'Reply' })).toHaveLength(1)
      unmount()

      serve([member(3, 3)])
      renderView()
      await screen.findByText('Body 3')
      expect(screen.getAllByRole('button', { name: 'Reply' })).toHaveLength(1)
      expect(bottomBar().contains(screen.getByRole('button', { name: 'Reply' }))).toBe(true)
    })
  })
})
