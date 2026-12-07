/**
 * The reading pane as one layout for every folder: a message read alone is a conversation of one,
 * with the same header as a conversation's newest message; the newest is on top, open, and never
 * folds; folded lines open by click, Enter or Space; N, P and O step and open; an earlier message
 * moves or is deleted alone, with Undo; Trash, Spam and Drafts read as conversations of one with
 * their own bar; the subject is as sent unless several messages share it; a phone's Reply answers
 * the message in view.
 */
import { act, render, screen, fireEvent, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createRef, type ComponentProps, type ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ConversationView } from '@/components/conversation-view'
import { MessageView, type MessageViewHandle } from '@/components/message-view'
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
    moveMessage: vi.fn(),
    listTrustedSenders: vi.fn(),
  }
})

import { bulkMessageAction, fetchConversation, fetchMessagePart, fetchStructure, listTrustedSenders, setMessageFlags } from '@/lib/api'

const BOB = { name: 'Bob', mailbox: 'bob', host: 'example.com', email: 'bob@example.com' }
const ALICE = { name: 'Alice', mailbox: 'alice', host: 'example.com', email: 'alice@example.com' }

/** Member `uid` of `folder` (INBOX), dated `day` October 2026, from Bob. */
function member(uid: number, day: number, extra: Partial<ConversationMember> = {}): ConversationMember {
  return {
    folder: 'INBOX',
    uid,
    uidValidity: 7,
    envelope: { from: [BOB], to: [ALICE], subject: uid === 1 ? 'Plan' : 'Re: Plan', date: `2026-10-${String(day).padStart(2, '0')}T10:00:00Z` },
    flags: ['\\Seen'],
    snippet: `Snippet ${uid}`,
    hasAttachments: false,
    messageId: `<m${uid}@example.com>`,
    inReplyTo: '',
    ...extra,
  }
}

/** The conversation's members, and every message's structure and body (`Body {uid}`). */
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
      },
      size: 100,
      text: '1',
      parts: [{ path: '1', type: 'text/plain', charset: 'utf-8', size: 10, role: 'text' }],
    }
    return Promise.resolve(structure)
  })
  vi.mocked(fetchMessagePart).mockImplementation((_account, _folder, uid) =>
    Promise.resolve({ bytes: new TextEncoder().encode(`Body ${uid}`), contentType: 'text/plain; charset=utf-8' }),
  )
}

function folder(name: string, attributes: string[] = []): Folder {
  return { name, delimiter: '/', attributes, uidValidity: 1, exists: 0, unseen: 0, uidNext: 1 }
}

const FOLDERS: Folder[] = [folder('INBOX'), folder('Archive'), folder('Sent'), folder('Trash'), folder('Bulk', ['\\Junk']), folder('Drafts', ['\\Drafts'])]
const SPECIAL = { trash: 'Trash', archive: 'Archive' }

function wrapper(preferences: Preferences) {
  const value = { preferences, setPreference: vi.fn(), resetLayout: vi.fn(), setFolderOrder: vi.fn(), setNotifyFolders: vi.fn() }
  return function Providers({ children }: { children: ReactNode }) {
    return (
      <PreferencesContext value={value}>
        <NotifyProvider>
          <TrustedSendersProvider>{children}</TrustedSendersProvider>
        </NotifyProvider>
      </PreferencesContext>
    )
  }
}

function renderConversation(props: Partial<ComponentProps<typeof ConversationView>> = {}, preferences: Preferences = {}) {
  return render(
    <ConversationView
      accountId="test"
      folder="INBOX"
      anchor={{ folder: 'INBOX', uid: 3, uidValidity: 7 }}
      refreshKey={0}
      specialFolders={SPECIAL}
      folders={FOLDERS}
      ownAddresses={['alice@example.com']}
      {...props}
    />,
    { wrapper: wrapper(preferences) },
  )
}

function renderSingle(props: Partial<ComponentProps<typeof MessageView>> = {}) {
  const shown = member(3, 3)
  return render(
    <MessageView
      accountId="test"
      folder="INBOX"
      uid={3}
      uidValidity={7}
      envelope={shown.envelope}
      flags={shown.flags}
      specialFolders={SPECIAL}
      folders={FOLDERS}
      ownAddresses={['alice@example.com']}
      {...props}
    />,
    { wrapper: wrapper({}) },
  )
}

/** The messages in order: `open` for an open message, `closed:{snippet}` for a folded line. */
function lines(): string[] {
  const list = document.querySelector('ol')
  if (list === null) return []
  return Array.from(list.children).map((item) => {
    if (item.querySelector('article')) return 'open'
    const button = item.querySelector('button')
    if (button?.getAttribute('aria-expanded') === 'false') return `closed:${item.textContent?.match(/Snippet \d+/)?.[0] ?? ''}`
    return `other:${button?.getAttribute('aria-label') ?? ''}`
  })
}

/** List item `n` (1-based). */
const line = (n: number) => document.querySelector(`ol > li:nth-child(${n})`) as HTMLElement

/** The folded line showing `snippet`. */
const folded = (snippet: string) => screen.getByText(snippet).closest('button') as HTMLButtonElement

/** What an open message's header offers: its heading and its own buttons. */
function header(article: HTMLElement) {
  return {
    /** The message is named by its heading, so a screen reader reads both alike. */
    namedByHeading: within(article).getByRole('heading', { level: 2 }).id === article.getAttribute('aria-labelledby'),
    heading: within(article).getByRole('heading', { level: 2 }).textContent,
    buttons: within(within(article).getByRole('toolbar', { name: 'Message actions' }))
      .getAllByRole('button')
      .map((button) => button.getAttribute('aria-label') ?? button.textContent),
  }
}

/** The pane bar's buttons, by name. */
function paneBar(): string[] {
  const bar = within(document.querySelector('[data-pane-toolbar]') as HTMLElement).getByRole('toolbar')
  return within(bar)
    .getAllByRole('button')
    .map((button) => button.getAttribute('aria-label') ?? button.textContent ?? '')
}

let media: MatchMediaControl

beforeEach(() => {
  media = installMatchMedia(1280)
  vi.mocked(setMessageFlags).mockReset().mockResolvedValue(undefined)
  vi.mocked(bulkMessageAction).mockReset()
  vi.mocked(listTrustedSenders).mockReset().mockResolvedValue([])
  vi.mocked(fetchConversation).mockReset()
  vi.mocked(fetchStructure).mockReset()
  vi.mocked(fetchMessagePart).mockReset()
})

afterEach(() => {
  media.restore()
})

describe('One layout', () => {
  it('a message read alone and a conversation’s newest message have the same header', async () => {
    serve([member(1, 1), member(2, 2), member(3, 3)])
    const { unmount } = renderSingle()
    await screen.findByText('Body 3')
    const alone = header(screen.getByRole('article'))
    // Alone is a conversation of one: the same list of messages, and nothing to fold.
    expect(lines()).toEqual(['open'])
    expect(fetchConversation).not.toHaveBeenCalled()
    unmount()

    renderConversation()
    await screen.findByText('Body 3')
    await waitFor(() => expect(lines()).toEqual(['open', 'closed:Snippet 2', 'closed:Snippet 1']))
    const newest = header(within(line(1)).getByRole('article'))

    expect(newest).toEqual(alone)
    expect(alone.namedByHeading).toBe(true)
    expect(alone.buttons).toEqual(['Reply', 'Reply all', 'Forward', 'More'])
    expect(alone.heading).toMatch(/^Bob, /)
  })

  it('shows the newest message first and open, and it never folds', async () => {
    serve([member(1, 1, { flags: [] }), member(2, 2), member(3, 3)])
    renderConversation()
    await waitFor(() => expect(lines()).toEqual(['open', 'closed:Snippet 2', 'open']))
    expect(await within(line(1)).findByText('Body 3')).toBeInTheDocument()

    // The newest has no toggle to fold it by; an earlier open one has.
    expect(line(1).querySelector('[data-message-toggle]')).toBeNull()
    expect(line(3).querySelector('[data-message-toggle][aria-expanded="true"]')).not.toBeNull()

    // A click on its header leaves it open.
    fireEvent.click(within(line(1)).getByRole('heading', { level: 2 }))
    fireEvent.click(within(line(1)).getByRole('article'))
    expect(lines()[0]).toBe('open')
  })

  it('opens a folded line in place on a click, focus on its header', async () => {
    serve([member(1, 1), member(2, 2), member(3, 3)])
    renderConversation()
    await waitFor(() => expect(lines()).toHaveLength(3))
    fireEvent.click(folded('Snippet 2'))
    await waitFor(() => expect(lines()).toEqual(['open', 'open', 'closed:Snippet 1']))
    expect(await within(line(2)).findByText('Body 2')).toBeInTheDocument()
    await waitFor(() => expect(line(2).querySelector('[data-message-toggle]')).toHaveFocus())
  })

  it('opens a folded line on Space, and names it by sender, date and preview', async () => {
    serve([member(1, 1), member(2, 2), member(3, 3)])
    const user = userEvent.setup()
    renderConversation()
    await waitFor(() => expect(lines()).toHaveLength(3))
    const toggle = folded('Snippet 1')
    expect(toggle).toHaveAccessibleName(/^Bob, .+, Snippet 1$/)
    toggle.focus()
    await user.keyboard(' ')
    await waitFor(() => expect(lines()).toEqual(['open', 'closed:Snippet 2', 'open']))
    await waitFor(() => expect(line(3).querySelector('[data-message-toggle]')).toHaveFocus())
  })
})

describe('The keys', () => {
  it('N and P step from line to line, and O opens or folds the current one', async () => {
    serve([member(1, 1), member(2, 2), member(3, 3)])
    const ref = createRef<MessageViewHandle>()
    renderConversation({ ref })
    await waitFor(() => expect(lines()).toHaveLength(3))
    await screen.findByText('Body 3')

    act(() => ref.current?.nextMessage())
    await waitFor(() => expect(folded('Snippet 2')).toHaveFocus())

    act(() => ref.current?.toggleMessage())
    await waitFor(() => expect(lines()).toEqual(['open', 'open', 'closed:Snippet 1']))
    act(() => ref.current?.toggleMessage())
    await waitFor(() => expect(lines()).toEqual(['open', 'closed:Snippet 2', 'closed:Snippet 1']))

    act(() => ref.current?.nextMessage())
    await waitFor(() => expect(folded('Snippet 1')).toHaveFocus())
    // Past the last line, N stays there.
    act(() => ref.current?.nextMessage())
    await waitFor(() => expect(folded('Snippet 1')).toHaveFocus())

    act(() => ref.current?.previousMessage())
    act(() => ref.current?.previousMessage())
    await waitFor(() => expect(line(1)).toHaveFocus())
    // O on the newest leaves it open.
    act(() => ref.current?.toggleMessage())
    expect(lines()[0]).toBe('open')
  })

  it('O on "N earlier messages" shows them', async () => {
    serve(Array.from({ length: 6 }, (_, i) => member(i + 1, 1)))
    const ref = createRef<MessageViewHandle>()
    renderConversation({ ref, anchor: { folder: 'INBOX', uid: 6, uidValidity: 7 } })
    await waitFor(() => expect(lines()).toEqual(['open', 'closed:Snippet 5', 'other:3 earlier messages', 'closed:Snippet 1']))

    act(() => ref.current?.nextMessage())
    act(() => ref.current?.nextMessage())
    act(() => ref.current?.toggleMessage())
    await waitFor(() => expect(lines()).toHaveLength(6))
    await waitFor(() => expect(folded('Snippet 4')).toHaveFocus())
  })

  it('R, A and F answer the newest open message unless another is chosen', async () => {
    serve([member(1, 1, { flags: [] }), member(2, 2), member(3, 3)])
    const onReply = vi.fn()
    const ref = createRef<MessageViewHandle>()
    renderConversation({ ref, onReply })
    await screen.findByText('Body 3')
    await screen.findByText('Body 1')

    act(() => ref.current?.forward())
    await waitFor(() => expect(onReply).toHaveBeenCalledTimes(1))
    expect(onReply.mock.calls[0]![0]).toMatchObject({ origin: { uid: 3, action: 'forward' } })
  })
})

describe('An earlier message alone', () => {
  async function openEarlier() {
    serve([member(1, 1), member(2, 2), member(3, 3)])
    const onMembersChanged = vi.fn()
    renderConversation({ onMembersChanged }, { confirmDelete: 'never' })
    await waitFor(() => expect(lines()).toHaveLength(3))
    fireEvent.click(folded('Snippet 2'))
    await within(line(2)).findByText('Body 2')
    return onMembersChanged
  }

  it('is deleted from its More, leaving the conversation, and Undo brings it back', async () => {
    const onMembersChanged = await openEarlier()
    vi.mocked(bulkMessageAction)
      .mockResolvedValueOnce({ results: [{ folder: 'INBOX', uid: 2, error: null, newUid: 40, uidValidity: 9 }] })
      .mockResolvedValueOnce({ results: [{ folder: 'Trash', uid: 40, error: null, newUid: 12, uidValidity: 7 }] })

    fireEvent.click(within(within(line(2)).getByRole('toolbar', { name: 'Message actions' })).getByRole('button', { name: 'More' }))
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Delete' }))

    await waitFor(() =>
      expect(bulkMessageAction).toHaveBeenCalledWith('test', {
        action: 'move',
        targets: [{ folder: 'INBOX', uid: 2, uidValidity: 7 }],
        destFolder: 'Trash',
      }),
    )
    await waitFor(() => expect(lines()).toEqual(['open', 'closed:Snippet 1']))
    expect(onMembersChanged).toHaveBeenCalledTimes(1)

    fireEvent.click(await screen.findByRole('button', { name: 'Undo' }))
    await waitFor(() =>
      expect(bulkMessageAction).toHaveBeenLastCalledWith('test', {
        action: 'move',
        targets: [{ folder: 'Trash', uid: 40, uidValidity: 9 }],
        destFolder: 'INBOX',
      }),
    )
    await waitFor(() => expect(onMembersChanged).toHaveBeenCalledTimes(2))
  })

  it('is moved from its More to a folder, the rest staying', async () => {
    await openEarlier()
    vi.mocked(bulkMessageAction).mockResolvedValueOnce({ results: [{ folder: 'INBOX', uid: 2, error: null, newUid: 41, uidValidity: 9 }] })

    fireEvent.click(within(within(line(2)).getByRole('toolbar', { name: 'Message actions' })).getByRole('button', { name: 'More' }))
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Move to' }))
    // The folders open in a menu of their own, beside the message's.
    const menus = await waitFor(() => {
      const open = screen.getAllByRole('menu')
      expect(open).toHaveLength(2)
      return open
    })
    fireEvent.click(within(menus[1]!).getByRole('menuitem', { name: 'Archive' }))

    await waitFor(() =>
      expect(bulkMessageAction).toHaveBeenCalledWith('test', {
        action: 'move',
        targets: [{ folder: 'INBOX', uid: 2, uidValidity: 7 }],
        destFolder: 'Archive',
      }),
    )
    await waitFor(() => expect(lines()).toEqual(['open', 'closed:Snippet 1']))
    expect(await screen.findByRole('button', { name: 'Undo' })).toBeInTheDocument()
  })

  it('the newest has no such actions of its own: the pane bar acts on the whole conversation', async () => {
    await openEarlier()
    fireEvent.click(within(within(line(1)).getByRole('toolbar', { name: 'Message actions' })).getByRole('button', { name: 'More' }))
    const menu = await screen.findByRole('menu')
    expect(within(menu).queryByRole('menuitem', { name: 'Delete' })).not.toBeInTheDocument()
    expect(within(menu).queryByRole('menuitem', { name: 'Move to' })).not.toBeInTheDocument()
  })
})

describe('Trash, Spam and Drafts', () => {
  it.each([
    ['Trash', ['Restore', 'Delete forever…', 'Mark as unread', 'Flag', 'Report spam', 'More']],
    ['Bulk', ['Archive', 'Delete', 'Mark as unread', 'Flag', 'Not spam', 'More']],
    ['Drafts', ['Archive', 'Delete', 'Flag', 'More']],
  ])('in %s, a message reads as a conversation of one, with the folder’s bar', async (name, bar) => {
    serve([member(3, 3, { folder: name })])
    renderSingle({ folder: name })
    await screen.findByText('Body 3')
    expect(lines()).toEqual(['open'])
    expect(header(screen.getByRole('article')).buttons).toEqual(['Reply', 'Reply all', 'Forward', 'More'])
    expect(screen.queryByRole('button', { name: /^(Expand|Collapse) all$/ })).not.toBeInTheDocument()
    expect(paneBar()).toEqual(bar)
  })
})

describe('The subject', () => {
  it('is as sent for a message read alone', async () => {
    serve([member(3, 3)])
    renderSingle()
    expect(await screen.findByRole('heading', { level: 1, name: 'Re: Plan' })).toBeInTheDocument()
  })

  it('is as sent for a conversation of one', async () => {
    serve([member(3, 3)])
    renderConversation()
    await waitFor(() => expect(lines()).toEqual(['open']))
    expect(screen.getByRole('heading', { level: 1, name: 'Re: Plan' })).toBeInTheDocument()
  })

  it('drops Re: and Fwd: for a conversation of several', async () => {
    serve([member(1, 1), member(3, 3)])
    renderConversation()
    await waitFor(() => expect(lines()).toHaveLength(2))
    expect(screen.getByRole('heading', { level: 1, name: 'Plan' })).toBeInTheDocument()
  })
})

describe('On a phone', () => {
  beforeEach(() => {
    media.restore()
    media = installMatchMedia(390)
  })

  it('the bottom bar’s Reply answers the open message in view', async () => {
    // Each message 400 px tall, the pane scrolled so the second one crosses its upper third.
    const rect = vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (this: HTMLElement) {
      const box = (top: number, height: number) => ({ top, bottom: top + height, left: 0, right: 0, width: 0, height, x: 0, y: top, toJSON: () => ({}) })
      if (this.parentElement?.tagName === 'OL') return box(Array.from(this.parentElement.children).indexOf(this) * 400, 400)
      if (this.querySelector(':scope > ol') !== null) return box(450, 900)
      return box(0, 0)
    })
    serve([member(1, 1), member(2, 2, { flags: [] }), member(3, 3)])
    const onReply = vi.fn()
    renderConversation({ onReply })
    await screen.findByText('Body 2')
    await screen.findByText('Body 3')
    const bottom = screen
      .getAllByRole('toolbar', { name: 'Conversation actions' })
      .find((toolbar) => within(toolbar).queryByRole('button', { name: 'Reply' }) !== null) as HTMLElement

    fireEvent.click(within(bottom).getByRole('button', { name: 'Reply' }))
    await waitFor(() => expect(onReply).toHaveBeenCalledTimes(1))
    expect(onReply.mock.calls[0]![0]).toMatchObject({ origin: { uid: 2, action: 'reply' } })
    rect.mockRestore()
  })
})
