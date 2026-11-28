import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { MessageView } from '@/components/message-view'
import { NotifyProvider } from '@/components/notice-host'
import { FilterLikeThisContext } from '@/context/filter-like-this-context'
import { TrustedSendersProvider } from '@/context/trusted-senders-provider'
import type { Folder, SpecialFolders } from '@/lib/api-types'
import { installMatchMedia, type MatchMediaControl } from '@/test-utils/match-media'

// A phone is touch: the header's More opens as the action sheet, whose rows can be read in order.
vi.mock('@/hooks/use-touch', () => ({ useTouch: () => true }))

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return { ...actual, listTrustedSenders: vi.fn(() => Promise.resolve([])) }
})

function folder(name: string, attributes: string[] = []): Folder {
  return { name, delimiter: '/', attributes, uidValidity: 1, exists: 0, unseen: 0, uidNext: 1 }
}

const folders: Folder[] = [folder('INBOX'), folder('Archive'), folder('Trash'), folder('Junk', ['\\Junk']), folder('Receipts')]
const specialFolders: SpecialFolders = { trash: 'Trash', archive: 'Archive' }

/** Answers the structure and the one text part of any message. */
function serveMessage() {
  vi.mocked(fetch).mockImplementation(async (input) => {
    const url = String(input)
    if (url.includes('/structure')) {
      const body = {
        headers: { subject: 'Hello', from: 'Bob <bob@example.com>', to: 'alice@example.org' },
        size: 100,
        text: '1',
        parts: [{ path: '1', type: 'text/plain', charset: 'utf-8', size: 5, role: 'text' }],
      }
      return new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } })
    }
    return new Response('Body.', { status: 200, headers: { 'Content-Type': 'text/plain; charset=utf-8' } })
  })
}

function Providers({ children }: { children: ReactNode }) {
  return (
    <NotifyProvider>
      <TrustedSendersProvider>
        <FilterLikeThisContext value={{ unavailableReason: undefined, open: vi.fn() }}>{children}</FilterLikeThisContext>
      </TrustedSendersProvider>
    </NotifyProvider>
  )
}

let media: MatchMediaControl | null = null

beforeEach(() => {
  media = installMatchMedia(390)
  vi.stubGlobal('fetch', vi.fn())
  serveMessage()
})

afterEach(() => {
  media?.restore()
  media = null
  vi.unstubAllGlobals()
})

async function renderPhoneMessage() {
  render(
    <MessageView
      accountId="test"
      folder="INBOX"
      uid={42}
      uidValidity={7}
      specialFolders={specialFolders}
      folders={folders}
      onReply={vi.fn()}
      onBack={vi.fn()}
      onOpenInWindow={vi.fn()}
    />,
    { wrapper: Providers },
  )
  await waitFor(() => expect(screen.getByText('Body.')).toBeInTheDocument())
}

// In the order a person meets them: filing first in the bar, replies first in the menu.
const BAR = ['Archive', 'Delete', 'Mark as unread', 'Move to']
const HEADER_MENU = [
  'Reply all',
  'Forward',
  'Forward as attachment',
  'Copy to',
  'Flag',
  'Report spam',
  'Filter mail like this',
  'Download',
  'Print',
  'View source',
]

/** The bottom bar's cells by accessible name (the bar is the toolbar holding Archive). */
function barNames(): string[] {
  const bar = screen
    .getAllByRole('toolbar', { name: 'Message actions' })
    .find((toolbar) => within(toolbar).queryByRole('button', { name: 'Archive' }) !== null)
  expect(bar).toBeDefined()
  return within(bar as HTMLElement)
    .getAllByRole('button')
    .map((button) => button.getAttribute('aria-label') ?? button.textContent ?? '')
}

async function headerMenuNames(): Promise<string[]> {
  const heading = screen.getByRole('heading', { level: 1, name: 'Hello' })
  // The header's own More, beside Reply; the top bar has none on a phone.
  const more = screen.getAllByRole('button', { name: 'More' })
  expect(more).toHaveLength(1)
  expect(heading.compareDocumentPosition(more[0]) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
  fireEvent.click(more[0])
  const sheet = await screen.findByRole('dialog')
  return Array.from(sheet.querySelectorAll<HTMLElement>('[data-sheet-row]')).map(
    (row) => row.querySelector('span')?.textContent ?? row.textContent ?? '',
  )
}

describe('MessageView on a phone', () => {
  it('puts Archive, Delete, Unread and Move in the bottom bar', async () => {
    await renderPhoneMessage()
    expect(barNames()).toEqual(BAR)
    expect(screen.getByRole('button', { name: 'Mark as unread' })).toHaveTextContent(/^Unread$/)
  })

  it('answers from the header: Reply, and More with the rest', async () => {
    await renderPhoneMessage()
    expect(screen.getByRole('button', { name: 'Reply' })).toBeInTheDocument()
    expect(await headerMenuNames()).toEqual(HEADER_MENU)
  })

  it('shows no action twice and no Open in new window', async () => {
    await renderPhoneMessage()
    const bar = barNames()
    const menu = await headerMenuNames()
    expect(bar.filter((name) => menu.includes(name))).toEqual([])
    expect(menu).not.toContain('Reply')
    expect(screen.queryByText('Open in new window')).not.toBeInTheDocument()
  })
})
