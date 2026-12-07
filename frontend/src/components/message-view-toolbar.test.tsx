/** MessageView: the toolbar by pane width, the gone state, one toolbar and the review follow-up. */
import { screen, waitFor, fireEvent, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ComponentProps } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { MessageView } from '@/components/message-view'
import { installMatchMedia } from '@/test-utils/match-media'
import {
  allFolders,
  bothSpecialFolders,
  folder,
  htmlMessage,
  moreButton,
  paneToolbar,
  render,
  serve,
  textMessage,
} from './message-view.test-utils'

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return {
    ...actual,
    setMessageFlags: vi.fn(),
    moveMessage: vi.fn(),
    copyMessage: vi.fn(),
    permanentlyDeleteMessage: vi.fn(),
    downloadAuthorizedFile: vi.fn(),
    // No trusted senders unless a test says otherwise.
    listTrustedSenders: vi.fn(() => Promise.resolve([])),
    trustSender: vi.fn(),
    bulkMessageAction: vi.fn(),
  }
})

import { listTrustedSenders, moveMessage, setMessageFlags } from '@/lib/api'

const mockedSetMessageFlags = vi.mocked(setMessageFlags)
const mockedMoveMessage = vi.mocked(moveMessage)
const mockedListTrustedSenders = vi.mocked(listTrustedSenders)

// A desktop viewport unless a test sets its own: a phone moves the message's actions to a bar
// at the bottom.
let desktopViewport: ReturnType<typeof installMatchMedia> | null = null
beforeEach(() => {
  desktopViewport = installMatchMedia(1280)
})
afterEach(() => {
  desktopViewport?.restore()
  desktopViewport = null
})

describe('MessageView toolbar by pane width', () => {
  const envelope = {
    from: [{ name: '', mailbox: 'alice', host: 'example.com', email: 'alice@example.com' }],
    to: [
      { name: '', mailbox: 'me', host: 'example.com', email: 'me@example.com' },
      { name: 'Bob', mailbox: 'bob', host: 'example.com', email: 'bob@example.com' },
    ],
    cc: [],
    subject: 'Hello',
    date: '2026-07-24T10:00:00Z',
  }
  let narrowStyle: HTMLStyleElement | null = null

  /** jsdom has no container queries: hiding `.hidden` is what a narrow pane does to
   * the folding buttons (`hidden @min-[32rem]:inline-flex`). */
  function makeNarrow() {
    narrowStyle = document.createElement('style')
    narrowStyle.textContent = '.hidden { display: none; }'
    document.head.appendChild(narrowStyle)
  }

  beforeEach(() => {
    vi.stubGlobal('fetch', vi.fn())
    serve(textMessage('Body.', { subject: 'Hello' }))
    mockedSetMessageFlags.mockReset()
    mockedMoveMessage.mockReset()
  })

  afterEach(() => {
    narrowStyle?.remove()
    narrowStyle = null
    vi.unstubAllGlobals()
  })

  async function renderView(props: Partial<ComponentProps<typeof MessageView>> = {}) {
    const onReply = vi.fn()
    const view = render(
      <MessageView
        accountId="test"
        folder="INBOX"
        uid={42}
        uidValidity={7}
        envelope={envelope}
        ownAddresses={['me@example.com']}
        specialFolders={bothSpecialFolders}
        folders={allFolders}
        onReply={onReply}
        {...props}
      />,
    )
    await waitFor(() => expect(screen.getByText('Body.')).toBeInTheDocument())
    return { onReply, ...view }
  }

  async function openMore(where: 'bar' | 'message') {
    fireEvent.click(moreButton(where))
    return screen.findByRole('menu')
  }

  it('keeps Reply and both Mores as buttons at any pane width', async () => {
    const wide = await renderView()
    expect(screen.getByRole('button', { name: 'Reply' })).toBeInTheDocument()
    expect(moreButton('bar')).toBeInTheDocument()
    expect(moreButton('message')).toBeInTheDocument()
    wide.unmount()

    makeNarrow()
    await renderView()
    expect(screen.getByRole('button', { name: 'Reply' })).toBeInTheDocument()
    expect(moreButton('bar')).toBeInTheDocument()
    expect(moreButton('message')).toBeInTheDocument()
  })

  it('wide: Reply all and Forward are buttons, not More items', async () => {
    await renderView()

    expect(screen.getByRole('button', { name: 'Reply all' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Forward' })).toBeInTheDocument()
    const menu = await openMore('message')
    expect(within(menu).queryByRole('menuitem', { name: 'Reply all' })).not.toBeInTheDocument()
    expect(within(menu).queryByRole('menuitem', { name: 'Forward' })).not.toBeInTheDocument()
  })

  it('narrow: Reply all in More replies exactly as the button does', async () => {
    const wide = await renderView()
    fireEvent.click(screen.getByRole('button', { name: 'Reply all' }))
    await waitFor(() => expect(wide.onReply).toHaveBeenCalledTimes(1))
    const fromButton = wide.onReply.mock.calls[0][0]
    wide.unmount()

    makeNarrow()
    const narrow = await renderView()
    expect(screen.queryByRole('button', { name: 'Reply all' })).not.toBeInTheDocument()
    const menu = await openMore('message')
    fireEvent.click(within(menu).getByRole('menuitem', { name: 'Reply all' }))

    await waitFor(() => expect(narrow.onReply).toHaveBeenCalledWith(fromButton))
    expect(fromButton.cc).toBe('Bob <bob@example.com>')
  })

  it('narrow: Mark unread in More sends the same flags as the button', async () => {
    mockedSetMessageFlags.mockResolvedValue(undefined)
    const wide = await renderView()
    fireEvent.click(await screen.findByRole('button', { name: 'Mark as unread' }))
    await waitFor(() => expect(mockedSetMessageFlags).toHaveBeenCalledTimes(1))
    const fromButton = mockedSetMessageFlags.mock.calls[0]
    wide.unmount()

    makeNarrow()
    await renderView()
    expect(screen.queryByRole('button', { name: 'Mark as unread' })).not.toBeInTheDocument()
    const menu = await openMore('bar')
    fireEvent.click(within(menu).getByRole('menuitem', { name: 'Mark as unread' }))

    await waitFor(() => expect(mockedSetMessageFlags).toHaveBeenCalledTimes(2))
    expect(mockedSetMessageFlags.mock.calls[1]).toEqual(fromButton)
    expect(fromButton).toEqual(['test', 'INBOX', 42, [], ['\\Seen'], 7])
  })

  it('moves the open message from Move, offering neither its own folder nor Drafts', async () => {
    mockedMoveMessage.mockResolvedValueOnce({ newUid: 3, uidValidity: 9 })
    const onMessageMoved = vi.fn()
    await renderView({
      folders: [...allFolders, { ...folder('Drafts'), attributes: ['\\Drafts'] }],
      onMessageMoved,
    })

    const menu = await openMore('bar')
    fireEvent.click(within(menu).getByRole('menuitem', { name: 'Move to' }))
    const destinations = await screen.findAllByRole('menuitem', { name: /^(INBOX|Trash|Receipts|Drafts)$/ })
    expect(destinations.map((item) => item.textContent)).toEqual(['Trash', 'Receipts'])
    fireEvent.click(screen.getByRole('menuitem', { name: 'Receipts' }))

    await waitFor(() => expect(mockedMoveMessage).toHaveBeenCalledWith('test', 'INBOX', 42, 'Receipts', 7))
    await waitFor(() => expect(onMessageMoved).toHaveBeenCalledWith('INBOX', 42))
  })

  it('touch, narrow: Previous and Next fold into More and act as the buttons do', async () => {
    const onPrevious = vi.fn()
    const onNext = vi.fn()
    const wide = await renderView({ onPrevious, onNext, hasPrevious: true, hasNext: true })
    const wideMenu = await openMore('bar')
    expect(within(wideMenu).queryByRole('menuitem', { name: 'Previous message' })).not.toBeInTheDocument()
    expect(within(wideMenu).queryByRole('menuitem', { name: 'Next message' })).not.toBeInTheDocument()
    wide.unmount()

    // What the coarse-pointer container query does to the Previous/Next group.
    narrowStyle = document.createElement('style')
    narrowStyle.textContent = '.pointer-coarse\\:\\@max-\\[28rem\\]\\:hidden { display: none; }'
    document.head.appendChild(narrowStyle)
    await renderView({ onPrevious, onNext, hasPrevious: true, hasNext: false })
    fireEvent.click(within(await openMore('bar')).getByRole('menuitem', { name: 'Previous message' }))
    expect(onPrevious).toHaveBeenCalledOnce()

    expect(within(await openMore('bar')).getByRole('menuitem', { name: 'Next message' })).toHaveAttribute('data-disabled')
  })

  it('shows Back below 1024 px and not at 1280 px', async () => {
    const media = installMatchMedia(390)
    try {
      const onBack = vi.fn()
      const phone = await renderView({ onBack })
      fireEvent.click(screen.getByRole('button', { name: 'Back' }))
      expect(onBack).toHaveBeenCalledOnce()
      phone.unmount()

      media.setWidth(1280)
      await renderView({ onBack })
      expect(screen.queryByRole('button', { name: 'Back' })).not.toBeInTheDocument()
    } finally {
      media.restore()
    }
  })
})

describe('MessageView gone state', () => {
  it('says the message was removed and links back to the list', async () => {
    const onBackToList = vi.fn()
    render(<MessageView accountId="test" folder="INBOX" uid={42} gone onBackToList={onBackToList} />)

    expect(screen.getByText('Message removed')).toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: 'Back to the list' }))
    expect(onBackToList).toHaveBeenCalledOnce()
  })
})

describe('MessageView one toolbar', () => {
  let foldStyle: HTMLStyleElement | null = null

  beforeEach(() => {
    vi.stubGlobal('fetch', vi.fn())
    serve(textMessage('Body.', { subject: 'Hello' }))
    mockedListTrustedSenders.mockReset().mockResolvedValue([])
  })

  afterEach(() => {
    foldStyle?.remove()
    foldStyle = null
    vi.unstubAllGlobals()
  })

  /** jsdom has no container queries: hides the toolbar buttons whose fold width (the
   * `@min-[…]` in their class) is one of `widths`, as a pane narrower than those does. */
  function foldAt(...widths: string[]) {
    foldStyle = document.createElement('style')
    foldStyle.textContent = `${widths.map((width) => `[class*="@min-[${width}]"]`).join(', ')} { display: none; }`
    document.head.appendChild(foldStyle)
  }

  async function renderView() {
    render(
      <MessageView
        accountId="test"
        folder="INBOX"
        uid={42}
        uidValidity={7}
        specialFolders={bothSpecialFolders}
        folders={allFolders}
      />,
    )
    await waitFor(() => expect(screen.getByText('Body.')).toBeInTheDocument())
  }

  const shownLabels = (toolbar: HTMLElement) =>
    within(toolbar)
      .getAllByRole('button')
      .filter((button) => window.getComputedStyle(button).display !== 'none')
      .map((button) => button.getAttribute('aria-label'))
  const barLabels = () => shownLabels(paneToolbar())
  const headerLabels = () => shownLabels(within(screen.getByRole('article')).getByRole('toolbar', { name: 'Message actions' }))

  async function moreItems(where: 'bar' | 'message') {
    fireEvent.click(moreButton(where))
    const menu = await screen.findByRole('menu')
    const items = within(menu)
      .getAllByRole('menuitem')
      .map((item) => item.textContent)
    fireEvent.keyDown(menu, { key: 'Escape' })
    await waitFor(() => expect(screen.queryByRole('menu')).not.toBeInTheDocument())
    return items
  }

  // The account here has no Spam folder: Report spam still shows (its first use makes one), and
  // folds like the rest. No fold width is also a label's, so hiding one hides no label.
  it('reads Archive, Delete, Unread, Flag, Report spam, More on the bar, and Reply, Reply all, Forward, More on the header', async () => {
    await renderView()
    expect(barLabels()).toEqual(['Archive', 'Delete', 'Mark as unread', 'Flag', 'Report spam', 'More'])
    expect(headerLabels()).toEqual(['Reply', 'Reply all', 'Forward', 'More'])
  })

  it('keeps the rest in the Mores, in their own order', async () => {
    await renderView()
    expect(await moreItems('bar')).toEqual(['Move to'])
    expect(await moreItems('message')).toEqual(['Forward as attachment', 'Copy to', 'Download', 'Print', 'View source'])
  })

  it('folds from the right: Flag goes to the top of More, above Move', async () => {
    foldAt('45rem', '49rem')
    await renderView()
    expect(barLabels()).toEqual(['Archive', 'Delete', 'Mark as unread', 'More'])
    expect((await moreItems('bar')).slice(0, 3)).toEqual(['Flag', 'Report spam', 'Move to'])
  })

  it('a narrower pane folds Delete, Unread and Flag together, in reading order', async () => {
    foldAt('49rem', '45rem', '41rem', '37rem')
    await renderView()
    expect(barLabels()).toEqual(['Archive', 'More'])
    expect((await moreItems('bar')).slice(0, 5)).toEqual(['Delete', 'Mark as unread', 'Flag', 'Report spam', 'Move to'])
  })

  it('every action but Reply and the Mores folds in the narrowest pane', async () => {
    foldAt('18rem', '16rem', '21rem', '19rem', '33rem', '37rem', '48rem', '41rem', '53rem', '45rem', '58rem', '49rem', '63rem')
    await renderView()
    expect(barLabels()).toEqual(['More'])
    expect(headerLabels()).toEqual(['Reply', 'More'])
    expect(await moreItems('bar')).toEqual(['Archive', 'Delete', 'Mark as unread', 'Flag', 'Report spam', 'Move to'])
    expect((await moreItems('message')).slice(0, 4)).toEqual(['Reply all', 'Forward', 'Forward as attachment', 'Copy to'])
  })

  it('shows a mail icon and "No message selected" with nothing open', () => {
    const { container } = render(<MessageView accountId="test" folder="INBOX" uid={null} />)
    const text = screen.getByText('No message selected')
    expect(text.parentElement).toHaveClass('items-center', 'justify-center', 'text-muted-foreground')
    expect(container.querySelector('svg.lucide-mail')).toHaveAttribute('aria-hidden')
  })
})

describe('MessageView review follow-up', () => {
  let media: ReturnType<typeof installMatchMedia> | null = null

  beforeEach(() => {
    vi.stubGlobal('fetch', vi.fn())
    serve(textMessage('Body.', { subject: 'Hello' }))
    mockedListTrustedSenders.mockReset().mockResolvedValue([])
  })

  afterEach(() => {
    media?.restore()
    media = null
    vi.unstubAllGlobals()
  })

  function view(props: Partial<ComponentProps<typeof MessageView>> = {}) {
    return (
      <MessageView
        accountId="test"
        folder="INBOX"
        uid={42}
        uidValidity={7}
        specialFolders={bothSpecialFolders}
        folders={allFolders}
        positionLabel="3 of 12"
        hasPrevious
        hasNext
        onPrevious={vi.fn()}
        onNext={vi.fn()}
        {...props}
      />
    )
  }

  async function renderView(props: Partial<ComponentProps<typeof MessageView>> = {}) {
    const result = render(view(props))
    await waitFor(() => expect(screen.getByText('Body.')).toBeInTheDocument())
    return result
  }

  const toolbar = () => paneToolbar()

  /** The toolbar left to right: each button's name, `|` for a group divider. */
  const toolbarSequence = () =>
    Array.from(toolbar().children).map((element) =>
      element.getAttribute('aria-hidden') === 'true' ? '|' : element.getAttribute('aria-label'),
    )

  describe('toolbar', () => {
    it('reads Archive · Delete · Unread · Flag · Report spam · More on the bar; Reply, Reply all and Forward are on the header', async () => {
      await renderView()
      expect(toolbarSequence()).toEqual(['Archive', 'Delete', 'Mark as unread', 'Flag', 'Report spam', 'More'])
      const header = within(screen.getByRole('article')).getByRole('toolbar', { name: 'Message actions' })
      expect(within(header).getAllByRole('button').map((button) => button.getAttribute('aria-label'))).toEqual([
        'Reply',
        'Reply all',
        'Forward',
        'More',
      ])
    })

    it('has Move as the first item of More', async () => {
      await renderView()
      fireEvent.click(moreButton('bar'))
      const items = within(await screen.findByRole('menu')).getAllByRole('menuitem')
      expect(items[0]).toHaveTextContent('Move to')
      expect(within(toolbar()).queryByRole('button', { name: 'Move to' })).not.toBeInTheDocument()
    })

    it('labels Archive and Delete when the toolbar’s container has room; the others stay icons', async () => {
      await renderView()
      for (const name of ['Archive', 'Delete']) {
        const button = within(toolbar()).getByRole('button', { name })
        expect(button).toHaveClass('not-pointer-coarse:@min-[59rem]:w-auto', 'pointer-coarse:@min-[72rem]:w-auto')
        expect(within(button).getByText(name)).toHaveClass(
          'hidden',
          'not-pointer-coarse:@min-[59rem]:inline',
          'pointer-coarse:@min-[72rem]:inline',
        )
      }
      expect(within(toolbar()).getByRole('button', { name: 'Flag' }).textContent).toBe('')
      for (const name of ['Reply', 'Reply all', 'Forward']) {
        expect(screen.getByRole('button', { name }).textContent).toBe('')
      }
      // The container the queries answer to is the toolbar's header, not the viewport.
      expect(toolbar().closest('.\\@container')).not.toBeNull()
    })
  })

  describe('while rows are ticked in the list', () => {
    it('keeps only Back and Previous/Next on the bar, and the reply group on the header', async () => {
      media = installMatchMedia(820)
      await renderView({ listSelecting: true, onBack: vi.fn() })

      expect(within(document.querySelector('[data-pane-toolbar]') as HTMLElement).queryByRole('toolbar')).not.toBeInTheDocument()
      for (const name of ['Archive', 'Delete', 'Flag', 'Move to']) {
        expect(screen.queryByRole('button', { name })).not.toBeInTheDocument()
      }
      for (const name of ['Back', 'Previous message', 'Next message', 'Reply', 'Reply all', 'Forward']) {
        expect(screen.getByRole('button', { name })).toBeInTheDocument()
      }
      expect(screen.getByText('3 of 12').parentElement).not.toHaveClass('pointer-coarse:@max-[28rem]:hidden')
    })

    it('brings the message actions back when the selection clears', async () => {
      const { rerender } = await renderView({ listSelecting: true })
      expect(screen.queryByRole('button', { name: 'Archive' })).not.toBeInTheDocument()

      rerender(view({ listSelecting: false }))

      expect(toolbarSequence()).toEqual(['Archive', 'Delete', 'Mark as unread', 'Flag', 'Report spam', 'More'])
    })
  })

  describe('reading column', () => {
    it('lets toolbar, header and an HTML frame span the pane, with no max-width column', async () => {
      media = installMatchMedia(1920)
      serve(htmlMessage('<p>Newsletter</p>', [], { subject: 'Hello' }))
      const { container } = render(view())
      const frame = await screen.findByTitle('Message content')

      const pane = container.firstElementChild as HTMLElement
      for (const start of [toolbar(), screen.getByRole('heading', { level: 1 }), frame]) {
        for (let element: HTMLElement | null = start; element && element !== pane.parentElement; element = element.parentElement) {
          expect(element.className).not.toMatch(/(^|\s)max-w-(?!\[72ch\])/)
        }
      }
      // The bar sits in the pane itself, above the scrolling column.
      expect(toolbar().closest('.\\@container')?.parentElement).toBe(pane)
    })

    it('keeps plain text at 15 px in a 72ch measure', async () => {
      await renderView()
      expect(screen.getByText('Body.')).toHaveClass('text-[0.9375rem]', 'max-w-[72ch]')
    })

    // A plain body reads in its own direction, not the interface's.
    it('gives plain text its own direction', async () => {
      await renderView()
      expect(screen.getByText('Body.')).toHaveAttribute('dir', 'auto')
    })

    it('puts "N of M" with Back and Previous/Next, before the actions', async () => {
      media = installMatchMedia(820)
      await renderView({ onBack: vi.fn() })

      const position = screen.getByText('3 of 12')
      const navigation = position.parentElement as HTMLElement
      expect(within(navigation).getByRole('button', { name: 'Previous message' })).toBeInTheDocument()
      expect(within(navigation).getByRole('button', { name: 'Next message' })).toBeInTheDocument()
      expect(navigation.parentElement).toContainElement(screen.getByRole('button', { name: 'Back' }))
      expect(navigation.parentElement).not.toContainElement(toolbar())
      expect(position.compareDocumentPosition(toolbar()) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    })

    it('has a 24 px subject on desktop and tablet', async () => {
      media = installMatchMedia(1280)
      await renderView()
      expect(screen.getByRole('heading', { level: 1, name: 'Hello' })).toHaveClass('text-2xl')
    })
  })

  describe('phone', () => {
    it('uses the compact header: an 18 px subject in two lines with the full subject as its title', async () => {
      media = installMatchMedia(390)
      await renderView({ onBack: vi.fn() })

      const heading = screen.getByRole('heading', { level: 1, name: 'Hello' })
      expect(heading).toHaveClass('text-lg', 'line-clamp-2')
      expect(heading).toHaveAttribute('title', 'Hello')
    })

    it('has Back and no Menu button', async () => {
      media = installMatchMedia(390)
      await renderView({ onBack: vi.fn() })

      expect(screen.getByRole('button', { name: 'Back' })).toBeInTheDocument()
      expect(screen.queryByRole('button', { name: 'Menu' })).not.toBeInTheDocument()
    })
  })
})
