import { render as rtlRender, screen, waitFor, fireEvent, within, type RenderOptions } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { act, createRef, type ComponentProps, type ReactElement, type ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { MessageView, type MessageViewHandle } from '@/components/message-view'
import { PreferencesContext } from '@/context/preferences-context'
import { AppConnectionContext, type AppConnectionValue } from '@/context/connection-context'
import type { Preferences } from '@/lib/preferences'
import { installMatchMedia } from '@/test-utils/match-media'
import { NotifyProvider } from '@eigenpost/ui/components/notice-host'
import { useUndoKey, type UndoKey } from '@eigenpost/ui/lib/notify'
import { TrustedSendersProvider } from '@/context/trusted-senders-provider'
import type { MessagePart, MessageStructureHeaders, SpecialFolders } from '@eigenpost/api/types'
import type { ComposeInitialValues } from '@/components/compose-view'
import { attributionLine } from '@/lib/reply'

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return {
    ...actual,
    setMessageFlags: vi.fn(),
    moveMessage: vi.fn(),
    copyMessage: vi.fn(),
    permanentlyDeleteMessage: vi.fn(),
    downloadAuthorizedFile: vi.fn(),
    listTrustedSenders: vi.fn(),
    trustSender: vi.fn(),
    bulkMessageAction: vi.fn(),
  }
})

import {
  bulkMessageAction,
  copyMessage,
  downloadAuthorizedFile,
  listTrustedSenders,
  moveMessage,
  permanentlyDeleteMessage,
  setMessageFlags,
  trustSender,
} from '@/lib/api'
import type { Folder } from '@eigenpost/api/types'

function Providers({ children }: { children: ReactNode }) {
  return (
    <NotifyProvider>
      <TrustedSendersProvider>{children}</TrustedSendersProvider>
    </NotifyProvider>
  )
}

function render(ui: ReactElement, options?: RenderOptions) {
  return rtlRender(ui, { wrapper: Providers, ...options })
}

/** The bottom message: the one notice with a Dismiss button. */
function bottomMessage(role: 'alert' | 'status'): HTMLElement {
  const found = screen
    .getAllByRole(role)
    .filter((element) => within(element).queryByRole('button', { name: 'Dismiss' }) !== null)
  expect(found).toHaveLength(1)
  return found[0]
}

function findBottomMessage(role: 'alert' | 'status'): Promise<HTMLElement> {
  return waitFor(() => bottomMessage(role))
}

/** The pane bar's toolbar: what acts on the message. */
function paneToolbar(): HTMLElement {
  return within(document.querySelector('[data-pane-toolbar]') as HTMLElement).getByRole('toolbar')
}

/** The More on the pane bar, or on the message's own header. */
function moreButton(where: 'bar' | 'message'): HTMLElement {
  return within(where === 'bar' ? paneToolbar() : screen.getByRole('article')).getByRole('button', { name: 'More' })
}

const mockedSetMessageFlags = vi.mocked(setMessageFlags)
const mockedMoveMessage = vi.mocked(moveMessage)
const mockedCopyMessage = vi.mocked(copyMessage)
const mockedPermanentlyDeleteMessage = vi.mocked(permanentlyDeleteMessage)
const mockedDownloadAuthorizedFile = vi.mocked(downloadAuthorizedFile)
const mockedListTrustedSenders = vi.mocked(listTrustedSenders)
const mockedTrustSender = vi.mocked(trustSender)
const mockedBulkMessageAction = vi.mocked(bulkMessageAction)

const bothSpecialFolders: SpecialFolders = { trash: 'Trash', archive: 'Archive' }

function folder(name: string): Folder {
  return { name, delimiter: '/', attributes: [], uidValidity: 1, exists: 0, unseen: 0, uidNext: 1 }
}

const allFolders: Folder[] = [folder('INBOX'), folder('Trash'), folder('Receipts')]

const BASE = `${import.meta.env.VITE_API_BASE_URL}/api/v1/accounts/test/folders`

function jsonErrorResponse(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  })
}

// --- A fake server for `structure` and `parts/{path}`.

type Content = string | Uint8Array<ArrayBuffer>

/** A part as the structure lists it, plus what `parts/{path}` serves for it. */
interface FakePart extends MessagePart {
  content?: Content
  /** `parts/{path}` answers with this error status instead. */
  status?: number
}

interface FakeMessage {
  headers?: MessageStructureHeaders
  text?: string
  html?: string
  parts: FakePart[]
  /** What `parts/-` serves. */
  raw?: string
  /** The folder's UIDVALIDITY: a request naming another one gets 409. */
  uidValidity?: number
}

function bytesOf(content: Content): Uint8Array<ArrayBuffer> {
  return typeof content === 'string' ? new TextEncoder().encode(content) : content
}

function textPart(path: string, content: Content, extra: Partial<FakePart> = {}): FakePart {
  return {
    path,
    type: 'text/plain',
    charset: 'utf-8',
    size: bytesOf(content).length,
    role: 'text',
    content,
    ...extra,
  }
}

function htmlPart(path: string, content: Content, extra: Partial<FakePart> = {}): FakePart {
  return textPart(path, content, { type: 'text/html', role: 'html', ...extra })
}

function attachment(path: string, type: string, filename: string | undefined, content: Content = 'x'): FakePart {
  return { path, type, size: bytesOf(content).length, role: 'attachment', filename, content }
}

function inlineImage(path: string, contentId: string, extra: Partial<FakePart> = {}): FakePart {
  return { path, type: 'image/png', size: 4, contentId, role: 'inline', content: new Uint8Array([137, 80, 78, 71]), ...extra }
}

/** A text-only message with `body` as part 1. */
function textMessage(body: string, headers: MessageStructureHeaders = {}, more: FakePart[] = []): FakeMessage {
  return { headers, text: '1', parts: [textPart('1', body), ...more] }
}

/** An HTML-only message with `html` as part 1. */
function htmlMessage(html: Content, more: FakePart[] = [], headers: MessageStructureHeaders = {}): FakeMessage {
  return { headers, html: '1', parts: [htmlPart('1', html), ...more] }
}

/** `messages/{uid}/structure` or `messages/{uid}/parts/{path}`, without the query. */
function routeOf(url: string): { uid: number; path: string; uidValidity: number | undefined } {
  const match = /\/messages\/(\d+)\/([^?]+)(?:\?uidValidity=(\d+))?$/.exec(url)
  if (match === null) throw new Error(`unexpected request ${url}`)
  return { uid: Number(match[1]), path: match[2], uidValidity: match[3] === undefined ? undefined : Number(match[3]) }
}

function answer(message: FakeMessage | undefined, path: string, uidValidity: number | undefined): Response {
  if (message === undefined) return jsonErrorResponse(404, { error: 'not_found', message: 'no such message' })
  if (message.uidValidity !== undefined && uidValidity !== message.uidValidity) {
    return jsonErrorResponse(409, { error: 'uid_validity_changed', message: 'folder changed; reload' })
  }
  if (path === 'structure') {
    const parts = message.parts.map((part) => {
      const listed: MessagePart & { content?: Content; status?: number } = { ...part }
      delete listed.content
      delete listed.status
      return listed
    })
    const body = { headers: message.headers ?? {}, size: 1000, text: message.text, html: message.html, parts }
    return new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } })
  }
  if (path === 'parts/-') {
    return new Response(message.raw ?? 'Subject: raw\r\n\r\nraw body', {
      status: 200,
      headers: { 'Content-Type': 'message/rfc822' },
    })
  }
  const part = message.parts.find((candidate) => `parts/${candidate.path}` === path)
  if (part === undefined) return jsonErrorResponse(404, { error: 'not_found', message: 'no such part' })
  if (part.status !== undefined) return jsonErrorResponse(part.status, { error: 'internal', message: 'failed' })
  const contentType = part.charset ? `${part.type}; charset=${part.charset}` : part.type
  return new Response(bytesOf(part.content ?? ''), { status: 200, headers: { 'Content-Type': contentType } })
}

/** Serves `messages` (one message for every UID, or one per UID) through `fetch`.
 * `before` runs before each answer, e.g. to hold it. */
function serve(messages: FakeMessage | Record<number, FakeMessage>, before?: (path: string) => Promise<void>) {
  vi.mocked(fetch).mockImplementation(async (input) => {
    const { uid, path, uidValidity } = routeOf(String(input))
    await before?.(path)
    const message = 'parts' in messages ? (messages as FakeMessage) : (messages as Record<number, FakeMessage>)[uid]
    return answer(message, path, uidValidity)
  })
}

/** The paths requested so far (`structure`, `parts/1`, …), in order. */
function requested(): string[] {
  return vi.mocked(fetch).mock.calls.map(([input]) => routeOf(String(input)).path)
}

async function frameDocument(): Promise<Document> {
  const iframe = await screen.findByTitle('Message content')
  return new DOMParser().parseFromString(iframe.getAttribute('srcdoc') ?? '', 'text/html')
}

async function srcDoc(): Promise<string> {
  const iframe = await screen.findByTitle('Message content')
  return iframe.getAttribute('srcdoc') ?? ''
}

function windows1252(text: string): Uint8Array<ArrayBuffer> {
  const map: Record<string, number> = { '—': 0x97, '€': 0x80, '“': 0x93, '”': 0x94 }
  return new Uint8Array([...text].map((char) => map[char] ?? char.charCodeAt(0)))
}

/** `URL.createObjectURL`/`revokeObjectURL` stubs (jsdom has neither), recording blobs. */
function stubObjectUrls() {
  const original = { create: URL.createObjectURL, revoke: URL.revokeObjectURL }
  const blobs: Blob[] = []
  URL.createObjectURL = vi.fn((blob: Blob) => {
    blobs.push(blob)
    return `blob:http://localhost/${blobs.length}`
  })
  URL.revokeObjectURL = vi.fn()
  return {
    blobs,
    restore() {
      URL.createObjectURL = original.create
      URL.revokeObjectURL = original.revoke
    },
  }
}

/** A tab `window.open` returns: records where it was pointed. */
function stubWindowOpen() {
  const tab = { opener: {} as unknown, location: { href: '' }, close: vi.fn() }
  const open = vi.spyOn(window, 'open').mockReturnValue(tab as unknown as Window)
  return { tab, open }
}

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

describe('MessageView', () => {
  beforeEach(() => {
    vi.stubGlobal('fetch', vi.fn())
    mockedSetMessageFlags.mockReset()
    mockedMoveMessage.mockReset()
    mockedCopyMessage.mockReset()
    mockedPermanentlyDeleteMessage.mockReset()
    mockedDownloadAuthorizedFile.mockReset()
    mockedListTrustedSenders.mockReset().mockResolvedValue([])
    mockedTrustSender.mockReset()
  })

  afterEach(() => {
    vi.unstubAllGlobals()
    vi.restoreAllMocks()
  })

  it('renders a placeholder when uid is null', () => {
    render(<MessageView accountId="test" folder="INBOX" uid={null} />)

    expect(screen.getByText(/no message selected/i)).toBeInTheDocument()
    expect(fetch).not.toHaveBeenCalled()
  })

  it('renders a placeholder when folder is null', () => {
    render(<MessageView accountId="test" folder={null} uid={42} />)

    expect(screen.getByText(/no message selected/i)).toBeInTheDocument()
  })

  describe('offline', () => {
    const offline: AppConnectionValue = {
      offline: true,
      eigenpostDown: false,
      mailDown: false,
      setEigenpostDown: () => {},
      setMailDown: () => {},
    }
    function renderOffline(ui: ReactElement) {
      return render(<AppConnectionContext value={offline}>{ui}</AppConnectionContext>)
    }

    it('keeps the server actions visible, disabled as Offline', async () => {
      serve(textMessage('Body.', { subject: 'Hi' }))
      renderOffline(<MessageView accountId="test" folder="INBOX" uid={42} specialFolders={bothSpecialFolders} />)

      await waitFor(() => expect(screen.getByText('Body.')).toBeInTheDocument())
      const archive = screen.getByRole('button', { name: 'Archive' })
      expect(archive).toHaveAttribute('aria-disabled', 'true')
      expect(archive).toHaveAttribute('aria-description', 'Offline')
      fireEvent.click(archive)
      expect(mockedMoveMessage).not.toHaveBeenCalled()
    })

    it('shows "Not available offline" for a message not kept on this device', async () => {
      vi.mocked(fetch).mockRejectedValue(new TypeError('Failed to fetch'))
      renderOffline(<MessageView accountId="test" folder="INBOX" uid={42} />)

      expect(await screen.findByText('Not available offline')).toBeInTheDocument()
      expect(screen.queryByText(/^Server unreachable$/)).not.toBeInTheDocument()
    })
  })

  describe('opening', () => {
    it('fetches the structure, then only the body part, with uidValidity', async () => {
      serve({
        ...textMessage('Hello world.', { subject: 'Hi' }, [attachment('2', 'application/pdf', 'report.pdf')]),
        uidValidity: 7,
      })

      render(<MessageView accountId="test" folder="INBOX" uid={42} uidValidity={7} />)

      await waitFor(() => expect(screen.getByText('Hello world.')).toBeInTheDocument())
      expect(vi.mocked(fetch).mock.calls.map(([input]) => String(input))).toEqual([
        `${BASE}/INBOX/messages/42/structure?uidValidity=7`,
        `${BASE}/INBOX/messages/42/parts/1?uidValidity=7`,
      ])
      // Listed from the structure, not fetched.
      expect(screen.getByRole('button', { name: 'Open report.pdf' })).toBeInTheDocument()
      expect(requested()).not.toContain('parts/-')
      expect(requested()).not.toContain('parts/2')
    })

    it('reports a 409 uid_validity_changed on opening with onUidValidityChanged', async () => {
      serve({ ...textMessage('Body.'), uidValidity: 8 })
      const onUidValidityChanged = vi.fn()
      const onLoaded = vi.fn()

      render(
        <MessageView
          accountId="test"
          folder="INBOX"
          uid={42}
          uidValidity={7}
          onUidValidityChanged={onUidValidityChanged}
          onLoaded={onLoaded}
        />,
      )

      await waitFor(() => expect(onUidValidityChanged).toHaveBeenCalledTimes(1))
      expect(onLoaded).not.toHaveBeenCalled()
      expect(screen.queryByText('Body.')).not.toBeInTheDocument()
    })

    it('marks the message read through onLoaded once the body has loaded, setting no flag itself', async () => {
      serve(textMessage('Body.'))
      const onLoaded = vi.fn()

      render(<MessageView accountId="test" folder="INBOX" uid={42} onLoaded={onLoaded} />)

      await waitFor(() => expect(screen.getByText('Body.')).toBeInTheDocument())
      expect(onLoaded).toHaveBeenCalledTimes(1)
      expect(onLoaded).toHaveBeenCalledWith('INBOX', 42)
      expect(mockedSetMessageFlags).not.toHaveBeenCalled()
    })

    // Mark-as-read's delay counts from here.
    it('fires no onLoaded while the body is still loading, only once it has arrived', async () => {
      let releaseBody: () => void = () => {}
      const bodyHeld = new Promise<void>((resolve) => {
        releaseBody = resolve
      })
      serve(textMessage('Body.'), (path) => (path === 'parts/1' ? bodyHeld : Promise.resolve()))
      const onLoaded = vi.fn()

      render(<MessageView accountId="test" folder="INBOX" uid={42} onLoaded={onLoaded} />)

      // The structure has answered and the body has been asked for.
      await waitFor(() => expect(requested()).toEqual(['structure', 'parts/1']))
      await act(async () => {})
      expect(onLoaded).not.toHaveBeenCalled()
      expect(screen.queryByText('Body.')).not.toBeInTheDocument()

      await act(async () => releaseBody())

      await waitFor(() => expect(onLoaded).toHaveBeenCalledTimes(1))
      expect(screen.getByText('Body.')).toBeInTheDocument()
    })

    it('fires no onLoaded when the body fails', async () => {
      serve({ headers: {}, text: '1', parts: [textPart('1', 'Body.', { status: 500 })] })
      const onLoaded = vi.fn()

      render(<MessageView accountId="test" folder="INBOX" uid={42} onLoaded={onLoaded} />)

      await waitFor(() => expect(requested()).toEqual(['structure', 'parts/1']))
      await screen.findByRole('alert')
      expect(onLoaded).not.toHaveBeenCalled()
      expect(mockedSetMessageFlags).not.toHaveBeenCalled()
    })
  })

  describe('body', () => {
    it('decodes a UTF-8 HTML body with its charset, em dash included', async () => {
      serve(htmlMessage('<p>Café — résumé</p>'))

      render(<MessageView accountId="test" folder="INBOX" uid={42} />)

      expect(await srcDoc()).toContain('Café — résumé')
      expect(await srcDoc()).not.toContain('�')
    })

    it('decodes a windows-1252 HTML body with its charset', async () => {
      serve({ html: '1', parts: [htmlPart('1', windows1252('<p>A — “quoted” €5</p>'), { charset: 'windows-1252' })] })

      render(<MessageView accountId="test" folder="INBOX" uid={42} />)

      expect(await srcDoc()).toContain('A — “quoted” €5')
    })

    it('decodes a windows-1252 text body with its charset', async () => {
      serve({ text: '1', parts: [textPart('1', windows1252('Price — €5'), { charset: 'windows-1252' })] })

      render(<MessageView accountId="test" folder="INBOX" uid={42} />)

      expect(await screen.findByText('Price — €5')).toBeInTheDocument()
    })

    it('shows a text body with its URLs and addresses as links opening a new tab', async () => {
      serve(textMessage('Docs: https://example.com/docs?a=1&b=2. Mail bob@example.org (or see http://example.net/x).'))

      render(<MessageView accountId="test" folder="INBOX" uid={42} />)

      const url = await screen.findByRole('link', { name: 'https://example.com/docs?a=1&b=2' })
      expect(url).toHaveAttribute('href', 'https://example.com/docs?a=1&b=2')
      expect(url).toHaveAttribute('target', '_blank')
      expect(url).toHaveAttribute('rel', 'noopener noreferrer')
      const mail = screen.getByRole('link', { name: 'bob@example.org' })
      expect(mail).toHaveAttribute('href', 'mailto:bob@example.org')
      expect(mail).toHaveAttribute('target', '_blank')
      expect(mail).toHaveAttribute('rel', 'noopener noreferrer')
      expect(screen.getByRole('link', { name: 'http://example.net/x' })).toHaveAttribute('href', 'http://example.net/x')
      expect(screen.getAllByRole('link')).toHaveLength(3)
    })

    it('shows markup in a text body as text, never as elements', async () => {
      serve(textMessage('<b>bold</b> <a href="javascript:alert(1)">x</a> <img src=x onerror=alert(1)>'))

      const { container } = render(<MessageView accountId="test" folder="INBOX" uid={42} />)

      expect(await screen.findByText(/<b>bold<\/b>/)).toBeInTheDocument()
      expect(container.querySelector('b, img, a[href^="javascript"]')).toBeNull()
      expect(screen.queryByRole('link')).not.toBeInTheDocument()
    })

    it('prefers the HTML body when the message has both, fetching only it', async () => {
      serve({
        text: '1',
        html: '2',
        parts: [textPart('1', 'Plain version.'), htmlPart('2', '<p>HTML version.</p>')],
      })

      render(<MessageView accountId="test" folder="INBOX" uid={42} />)

      expect(await srcDoc()).toContain('HTML version.')
      expect(screen.queryByText('Plain version.')).not.toBeInTheDocument()
      expect(requested()).toEqual(['structure', 'parts/2'])
    })

    it('renders an HTML body inside a sandboxed iframe, not injected into the page DOM', async () => {
      serve(htmlMessage('<p>Hello <b>HTML</b> world.</p>'))

      render(<MessageView accountId="test" folder="INBOX" uid={42} />)

      const iframe = await screen.findByTitle('Message content')
      expect(iframe.tagName).toBe('IFRAME')
      expect(iframe.getAttribute('sandbox')).toBe('allow-same-origin allow-popups allow-popups-to-escape-sandbox')
      expect(iframe).toHaveAttribute('srcdoc', expect.stringContaining('Hello'))
      // The HTML lives only as the iframe's own srcdoc string, isolated in its own
      // document — never as live elements in the outer page's DOM.
      expect(document.querySelector('b')).not.toBeInTheDocument()
    })

    it('preserves inline styles and <style> blocks in an HTML body (the sandboxed iframe isolates them)', async () => {
      serve(htmlMessage('<style>.big { font-size: 2em; }</style><p style="color: red;">Styled paragraph.</p>'))

      render(<MessageView accountId="test" folder="INBOX" uid={42} />)

      const doc = await srcDoc()
      expect(doc).toContain('style="color: red;"')
      expect(doc).toContain('<style>.big { font-size: 2em; }</style>')
    })

    it('strips script tags from an HTML body before handing it to the iframe', async () => {
      serve(htmlMessage('<p>Hi</p><script>alert(1)</script>'))

      render(<MessageView accountId="test" folder="INBOX" uid={42} />)

      expect(await srcDoc()).not.toContain('<script>')
    })

    it('shows an empty-body message when the structure has no body and no parts', async () => {
      serve({ parts: [] })

      render(<MessageView accountId="test" folder="INBOX" uid={42} />)

      await waitFor(() => expect(screen.getByText('No content')).toBeInTheDocument())
      expect(requested()).toEqual(['structure'])
    })
  })

  describe('embedded images', () => {
    it('substitutes cid: images as data: URLs and leaves them out of the attachment list', async () => {
      serve(
        htmlMessage('<p><img src="cid:logo@example.com" width="48" height="16"></p>', [
          inlineImage('2', 'logo@example.com', { filename: 'logo.png' }),
        ]),
      )

      render(<MessageView accountId="test" folder="INBOX" uid={42} />)

      await waitFor(async () => expect((await frameDocument()).querySelector('img')?.getAttribute('src')).toMatch(/^data:image\/png;base64,/))
      expect(requested()).toEqual(['structure', 'parts/1', 'parts/2'])
      expect(screen.queryByText('logo.png')).not.toBeInTheDocument()
      expect(screen.queryByText(/attachment/)).not.toBeInTheDocument()
      // An embedded image isn't remote: no bar.
      expect(screen.queryByText('Remote images hidden.')).not.toBeInTheDocument()
    })

    it('keeps an embedded image the HTML does not reference in the attachment list, unfetched', async () => {
      serve(
        htmlMessage('<p><img src="cid:logo@example.com"></p>', [
          inlineImage('2', 'logo@example.com', { filename: 'logo.png' }),
          inlineImage('3', 'pasted@example.com'),
        ]),
      )

      render(<MessageView accountId="test" folder="INBOX" uid={42} />)

      expect(await screen.findByRole('button', { name: 'Open attachment.png' })).toBeInTheDocument()
      expect(screen.getByText('1 attachment')).toBeInTheDocument()
      expect(screen.queryByText('logo.png')).not.toBeInTheDocument()
      await waitFor(() => expect(requested()).toContain('parts/2'))
      expect(requested()).not.toContain('parts/3')
    })

    it('fetches at most 100 embedded images and leaves the rest blank', async () => {
      const images = Array.from({ length: 101 }, (_, index) => inlineImage(String(index + 2), `img${index}@example.com`))
      serve(htmlMessage(images.map((image) => `<img src="cid:${image.contentId}">`).join(''), images))

      render(<MessageView accountId="test" folder="INBOX" uid={42} />)

      const doc = await waitFor(async () => {
        const parsed = await frameDocument()
        expect(parsed.querySelectorAll('img')).toHaveLength(101)
        return parsed
      })
      const imgs = [...doc.querySelectorAll('img')]
      expect(imgs.slice(0, 100).every((img) => img.getAttribute('src')?.startsWith('data:image/png'))).toBe(true)
      expect(imgs[100].hasAttribute('src')).toBe(false)
      expect(imgs[100].hasAttribute('data-eigenpost-missing')).toBe(true)
      expect(requested().filter((path) => path !== 'structure' && path !== 'parts/1')).toHaveLength(100)
      expect(requested()).not.toContain('parts/102')
    })

    it('stops fetching embedded images at 10 MB in total, leaving the rest blank', async () => {
      const big = 4 * 1024 * 1024
      const images = [0, 1, 2].map((index) => inlineImage(String(index + 2), `big${index}@example.com`, { size: big }))
      serve(htmlMessage(images.map((image) => `<img src="cid:${image.contentId}">`).join(''), images))

      render(<MessageView accountId="test" folder="INBOX" uid={42} />)

      const doc = await waitFor(async () => {
        const parsed = await frameDocument()
        expect(parsed.querySelectorAll('img')).toHaveLength(3)
        return parsed
      })
      const imgs = [...doc.querySelectorAll('img')]
      expect(imgs[0].getAttribute('src')).toMatch(/^data:image\/png/)
      expect(imgs[1].getAttribute('src')).toMatch(/^data:image\/png/)
      expect(imgs[2].hasAttribute('data-eigenpost-missing')).toBe(true)
      expect(requested()).toEqual(['structure', 'parts/1', 'parts/2', 'parts/3'])
    })

    it('has at most 4 embedded-image fetches in flight', async () => {
      const images = Array.from({ length: 10 }, (_, index) => inlineImage(String(index + 2), `img${index}@example.com`))
      let inFlight = 0
      let most = 0
      serve(htmlMessage(images.map((image) => `<img src="cid:${image.contentId}">`).join(''), images), async (path) => {
        if (path === 'structure' || path === 'parts/1') return
        inFlight += 1
        most = Math.max(most, inFlight)
        await new Promise((resolve) => setTimeout(resolve, 5))
        inFlight -= 1
      })

      render(<MessageView accountId="test" folder="INBOX" uid={42} />)

      await screen.findByTitle('Message content')
      expect(requested()).toHaveLength(12)
      expect(most).toBe(4)
    })

    it('renders a failing embedded image as nothing and still shows the message', async () => {
      serve(htmlMessage('<p>Text</p><img src="cid:logo@example.com">', [inlineImage('2', 'logo@example.com', { status: 500 })]))
      vi.spyOn(console, 'warn').mockImplementation(() => {})

      render(<MessageView accountId="test" folder="INBOX" uid={42} />)

      const doc = await frameDocument()
      expect(doc.body.textContent).toContain('Text')
      expect(doc.querySelector('img')?.hasAttribute('data-eigenpost-missing')).toBe(true)
    })
  })

  describe('remote content', () => {
    const newsletter =
      '<p>News</p><img src="https://example.com/img/logo.png" width="120" height="32" alt="Example Weekly" style="width:120px;height:32px">'

    it('shows no bar when nothing was blocked', async () => {
      serve(htmlMessage('<p>Nothing remote <img src="data:image/png;base64,iVBORw0KGgo="></p>'))

      render(<MessageView accountId="test" folder="INBOX" uid={42} />)

      await screen.findByTitle('Message content')
      expect(screen.queryByText('Remote images hidden.')).not.toBeInTheDocument()
      expect(screen.queryByRole('button', { name: 'Load images' })).not.toBeInTheDocument()
    })

    it('shows the bar and renders blocked images as empty boxes of their size', async () => {
      serve(htmlMessage(newsletter))

      render(<MessageView accountId="test" folder="INBOX" uid={42} />)

      expect(await screen.findByText('Remote images hidden.')).toBeInTheDocument()
      const img = (await frameDocument()).querySelector('img')
      expect(img?.getAttribute('src')).toMatch(/^data:image\/gif;base64,/)
      expect(img?.getAttribute('width')).toBe('120')
      expect(img?.getAttribute('height')).toBe('32')
      expect(img?.getAttribute('style')).toContain('width:120px')
      expect(img?.hasAttribute('alt')).toBe(false)
      expect(await srcDoc()).not.toMatch(/\ssrc="https:/)
    })

    it('"Load images" re-renders with remote content, restoring the image, without refetching', async () => {
      serve(htmlMessage(newsletter))

      render(<MessageView accountId="test" folder="INBOX" uid={42} />)

      fireEvent.click(await screen.findByRole('button', { name: 'Load images' }))
      const calls = vi.mocked(fetch).mock.calls.length

      await waitFor(() => expect(screen.queryByText('Remote images hidden.')).not.toBeInTheDocument())
      const img = (await frameDocument()).querySelector('img')
      expect(img?.getAttribute('src')).toBe('https://example.com/img/logo.png')
      expect(img?.getAttribute('alt')).toBe('Example Weekly')
      expect(await srcDoc()).toContain('img-src data: https: http:')
      expect(vi.mocked(fetch).mock.calls.length).toBe(calls)
      expect(requested()).toEqual(['structure', 'parts/1'])
    })
  })

  describe('trusted senders', () => {
    const newsletter = '<p>News</p><img src="https://example.com/img/logo.png" alt="Example Weekly">'
    const fromAlice = { from: 'Alice Example <Alice@Example.com>' }

    it('renders a trusted sender\'s mail with remote content at once and no bar', async () => {
      mockedListTrustedSenders.mockResolvedValue([{ address: 'alice@example.com', createdAt: '2026-01-01T00:00:00Z' }])
      serve(htmlMessage(newsletter, [], fromAlice))

      render(<MessageView accountId="test" folder="INBOX" uid={42} />)

      await waitFor(async () =>
        expect((await frameDocument()).querySelector('img')?.getAttribute('src')).toBe('https://example.com/img/logo.png'),
      )
      expect(await srcDoc()).toContain('img-src data: https: http:')
      expect(screen.queryByText('Remote images hidden.')).not.toBeInTheDocument()
      expect(screen.queryByRole('button', { name: 'Load images' })).not.toBeInTheDocument()
    })

    it('keeps another sender\'s mail blocked', async () => {
      mockedListTrustedSenders.mockResolvedValue([{ address: 'bob@example.org', createdAt: '2026-01-01T00:00:00Z' }])
      serve(htmlMessage(newsletter, [], fromAlice))

      render(<MessageView accountId="test" folder="INBOX" uid={42} />)

      expect(await screen.findByRole('button', { name: 'Always from alice@example.com' })).toBeInTheDocument()
      expect(await srcDoc()).not.toMatch(/\ssrc="https:/)
    })

    it('"Always from" posts the lower-cased address, then allows remote content', async () => {
      mockedTrustSender.mockResolvedValueOnce(undefined)
      serve(htmlMessage(newsletter, [], fromAlice))

      render(<MessageView accountId="test" folder="INBOX" uid={42} />)

      fireEvent.click(await screen.findByRole('button', { name: 'Always from alice@example.com' }))

      await waitFor(() => expect(screen.queryByText('Remote images hidden.')).not.toBeInTheDocument())
      expect(mockedTrustSender).toHaveBeenCalledWith('alice@example.com')
      expect((await frameDocument()).querySelector('img')?.getAttribute('src')).toBe('https://example.com/img/logo.png')
      expect(requested()).toEqual(['structure', 'parts/1'])
    })

    it('a failed "Always from" keeps the message blocked and says so', async () => {
      vi.spyOn(console, 'warn').mockImplementation(() => {})
      mockedTrustSender.mockRejectedValueOnce(new Error('down'))
      serve(htmlMessage(newsletter, [], fromAlice))

      render(<MessageView accountId="test" folder="INBOX" uid={42} />)

      fireEvent.click(await screen.findByRole('button', { name: 'Always from alice@example.com' }))

      expect(await findBottomMessage('alert')).toHaveTextContent("Couldn't save")
      expect(screen.getByText('Remote images hidden.')).toBeInTheDocument()
      expect(await srcDoc()).not.toMatch(/\ssrc="https:/)
    })
  })

  describe('attachments', () => {
    it('saving an attachment fetches exactly its part through downloadAuthorizedFile', async () => {
      serve(textMessage('See attached.', {}, [attachment('2', 'application/pdf', 'report.pdf')]))
      mockedDownloadAuthorizedFile.mockResolvedValueOnce(undefined)

      render(<MessageView accountId="test" folder="INBOX" uid={42} uidValidity={7} />)

      fireEvent.click(await screen.findByRole('button', { name: 'Download report.pdf' }))

      expect(mockedDownloadAuthorizedFile).toHaveBeenCalledTimes(1)
      expect(mockedDownloadAuthorizedFile).toHaveBeenCalledWith(
        `${BASE}/INBOX/messages/42/parts/2?uidValidity=7`,
        'report.pdf',
      )
      expect(requested()).toEqual(['structure', 'parts/1'])
    })

    it.each([
      ['report.pdf', 'application/pdf', 'application/pdf'],
      ['photo.png', 'image/png', 'image/png'],
      ['scan.jpg', 'image/jpg', 'image/jpeg'],
      ['notes.txt', 'text/plain', 'text/plain;charset=utf-8'],
    ])('opens %s in a new tab from a %s blob', async (name, type, blobType) => {
      const part = attachment('2', type, name, 'content')
      if (type === 'text/plain') part.charset = 'utf-8'
      serve(textMessage('See attached.', {}, [part]))
      const urls = stubObjectUrls()
      const { tab, open } = stubWindowOpen()
      try {
        render(<MessageView accountId="test" folder="INBOX" uid={42} />)

        fireEvent.click(await screen.findByRole('button', { name: `Open ${name}` }))

        await waitFor(() => expect(tab.location.href).toBe('blob:http://localhost/1'))
        expect(open).toHaveBeenCalledWith('', '_blank')
        expect(tab.opener).toBeNull()
        expect(urls.blobs).toHaveLength(1)
        expect(urls.blobs[0].type).toBe(blobType)
        expect(requested()).toEqual(['structure', 'parts/1', 'parts/2'])
        expect(mockedDownloadAuthorizedFile).not.toHaveBeenCalled()
      } finally {
        urls.restore()
      }
    })

    it.each([
      ['page.html', 'text/html'],
      ['drawing.svg', 'image/svg+xml'],
    ])('downloads %s and never opens it in a tab', async (name, type) => {
      serve(textMessage('See attached.', {}, [attachment('2', type, name, '<script>alert(1)</script>')]))
      mockedDownloadAuthorizedFile.mockResolvedValueOnce(undefined)
      const urls = stubObjectUrls()
      const { open } = stubWindowOpen()
      try {
        render(<MessageView accountId="test" folder="INBOX" uid={42} />)

        expect(await screen.findByText(name)).toBeInTheDocument()
        expect(screen.queryByRole('button', { name: `Open ${name}` })).not.toBeInTheDocument()
        fireEvent.click(screen.getByRole('button', { name: `Download ${name}` }))

        expect(mockedDownloadAuthorizedFile).toHaveBeenCalledWith(`${BASE}/INBOX/messages/42/parts/2`, name)
        expect(open).not.toHaveBeenCalled()
        expect(urls.blobs).toHaveLength(0)
        expect(requested()).toEqual(['structure', 'parts/1'])
      } finally {
        urls.restore()
      }
    })

    it('names an attachment from its type when it has no file name', async () => {
      serve(
        textMessage('See attached.', {}, [
          attachment('2', 'application/pdf', undefined),
          attachment('3', 'application/octet-stream', undefined),
        ]),
      )
      mockedDownloadAuthorizedFile.mockResolvedValue(undefined)

      render(<MessageView accountId="test" folder="INBOX" uid={42} />)

      expect(await screen.findByText('attachment.pdf')).toBeInTheDocument()
      fireEvent.click(screen.getByRole('button', { name: 'Download attachment.bin' }))
      expect(mockedDownloadAuthorizedFile).toHaveBeenCalledWith(`${BASE}/INBOX/messages/42/parts/3`, 'attachment.bin')
      expect(screen.queryByText('No content')).not.toBeInTheDocument()
    })

    it('lists an attachment-only message without a "No content" line', async () => {
      serve({ parts: [attachment('1', 'application/octet-stream', undefined)] })

      render(<MessageView accountId="test" folder="INBOX" uid={42} />)

      expect(await screen.findByText('attachment.bin')).toBeInTheDocument()
      expect(screen.queryByText('No content')).not.toBeInTheDocument()
    })
  })

  it('decodes RFC 2047 encoded-word subjects when falling back to the structure headers', async () => {
    const encodedSubject = `=?UTF-8?B?${Buffer.from('Café Meeting').toString('base64')}?=`
    serve(textMessage('Body.', { subject: encodedSubject }))

    render(<MessageView accountId="test" folder="INBOX" uid={42} />)

    await waitFor(() => expect(screen.getByText('Café Meeting')).toBeInTheDocument())
  })

  it('prefers the envelope prop for the header block over the structure headers', async () => {
    serve(textMessage('Body text.', { from: 'raw@example.com', subject: 'Raw Subject' }))

    render(
      <MessageView
        accountId="test"
        folder="INBOX"
        uid={42}
        envelope={{
          from: [{ name: '', mailbox: 'envelope', host: 'example.com', email: 'envelope@example.com' }],
          to: [{ name: '', mailbox: 'recipient', host: 'example.com', email: 'recipient@example.com' }],
          subject: 'Envelope Subject',
          date: '2026-07-24T10:00:00Z',
        }}
      />,
    )

    await waitFor(() => expect(screen.getByText('Envelope Subject')).toBeInTheDocument())
    expect(screen.getByRole('button', { name: 'envelope@example.com' })).toBeInTheDocument()
    expect(screen.queryByText('Raw Subject')).not.toBeInTheDocument()
  })

  it('toggles a raw-source view of the whole message (parts/-) from the overflow menu', async () => {
    serve({ ...textMessage('Hello world.', { subject: 'Hi' }), raw: 'Subject: Hi\r\n\r\nHello world.' })

    render(<MessageView accountId="test" folder="INBOX" uid={42} />)

    await waitFor(() => expect(screen.getByText('Hello world.')).toBeInTheDocument())
    expect(screen.queryByText(/Subject: Hi/)).not.toBeInTheDocument()
    expect(requested()).not.toContain('parts/-')

    fireEvent.click(screen.getByRole('button', { name: 'More' }))
    fireEvent.click(await screen.findByRole('menuitem', { name: 'View source' }))

    await waitFor(() => expect(screen.getByText(/Subject: Hi/)).toBeInTheDocument())
    expect(requested()).toContain('parts/-')
  })

  it('percent-encodes the folder name in the request URL', async () => {
    serve(textMessage('body'))

    render(<MessageView accountId="test" folder="Sub Folder" uid={7} />)

    await waitFor(() => expect(screen.getByText('body')).toBeInTheDocument())
    expect(vi.mocked(fetch).mock.calls.map(([input]) => String(input))).toEqual([
      `${BASE}/Sub%20Folder/messages/7/structure`,
      `${BASE}/Sub%20Folder/messages/7/parts/1`,
    ])
  })

  it('renders a distinct message for imap_unavailable', async () => {
    vi.mocked(fetch).mockResolvedValueOnce(jsonErrorResponse(502, { error: 'imap_unavailable', message: 'down' }))

    render(<MessageView accountId="test" folder="INBOX" uid={1} />)

    await waitFor(() => expect(screen.getByRole('alert')).toBeInTheDocument())
    expect(screen.getByText(/^Server unreachable$/)).toBeInTheDocument()
  })

  it('renders a distinct message for not_found', async () => {
    serve({})

    render(<MessageView accountId="test" folder="INBOX" uid={1} />)

    await waitFor(() => expect(screen.getByText(/message not found/i)).toBeInTheDocument())
  })

  it('shows an error when the body part fails after the structure loaded', async () => {
    serve({ text: '1', parts: [{ ...textPart('1', 'x'), status: 500 }] })

    render(<MessageView accountId="test" folder="INBOX" uid={1} />)

    expect(await screen.findByRole('alert')).toHaveTextContent('Something went wrong loading this message.')
  })

  it('does not show an aborted error response on the next message', async () => {
    let rejectJson: (reason: unknown) => void = () => {}
    const json = vi.fn(
      () =>
        new Promise((_, reject) => {
          rejectJson = reject
        }),
    )
    const abortedError = { ok: false, status: 500, headers: new Headers({ 'Content-Type': 'application/json' }), json } as unknown as Response
    vi.mocked(fetch)
      .mockResolvedValueOnce(abortedError)
      .mockReturnValueOnce(new Promise<Response>(() => {}))

    const { rerender } = render(<MessageView accountId="test" folder="INBOX" uid={1} />)
    await waitFor(() => expect(json).toHaveBeenCalled())

    rerender(<MessageView accountId="test" folder="INBOX" uid={2} />)
    await waitFor(() => expect(fetch).toHaveBeenCalledTimes(2))
    rejectJson(new DOMException('aborted', 'AbortError'))
    await new Promise((resolve) => setTimeout(resolve, 0))

    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
  })

  it('does not show a late body for the same UID in the previous folder', async () => {
    let resolveOld: (response: Response) => void = () => {}
    vi.mocked(fetch)
      .mockReturnValueOnce(
        new Promise<Response>((resolve) => {
          resolveOld = resolve
        }),
      )
      .mockReturnValueOnce(new Promise<Response>(() => {}))
    const onLoaded = vi.fn()

    const { rerender } = render(<MessageView accountId="test" folder="INBOX" uid={1} onLoaded={onLoaded} />)
    rerender(<MessageView accountId="test" folder="Archive" uid={1} onLoaded={onLoaded} />)
    await waitFor(() => expect(fetch).toHaveBeenCalledTimes(2))
    resolveOld(answer(textMessage('Old body.', { subject: 'Old' }), 'structure', undefined))
    await new Promise((resolve) => setTimeout(resolve, 0))

    expect(screen.queryByText('Old body.')).not.toBeInTheDocument()
    expect(onLoaded).not.toHaveBeenCalled()
    // The old message's body part is never requested.
    expect(fetch).toHaveBeenCalledTimes(2)
  })

  it('reports a found body with onLoaded and a 404 with onNotFound', async () => {
    serve({ 1: textMessage('Hello.', { subject: 'Hi' }) })
    const onLoaded = vi.fn()
    const onNotFound = vi.fn()

    const { rerender } = render(
      <MessageView accountId="test" folder="INBOX" uid={1} onLoaded={onLoaded} onNotFound={onNotFound} />,
    )
    await waitFor(() => expect(onLoaded).toHaveBeenCalledWith('INBOX', 1))

    rerender(<MessageView accountId="test" folder="Archive" uid={2} onLoaded={onLoaded} onNotFound={onNotFound} />)
    await waitFor(() => expect(onNotFound).toHaveBeenCalledWith('Archive', 2))
    expect(onLoaded).toHaveBeenCalledTimes(1)
    expect(onNotFound).toHaveBeenCalledTimes(1)
  })

  describe('header actions', () => {
    it('renders Archive, Delete and Flag on the pane bar, then Reply, Reply all and Forward on the header, when both special folders resolve', async () => {
      serve(textMessage('Body.', { subject: 'Hi' }))

      render(<MessageView accountId="test" folder="INBOX" uid={1} specialFolders={bothSpecialFolders} />)

      await waitFor(() => expect(screen.getByText('Body.')).toBeInTheDocument())

      // Icon-only buttons: accessible name comes from aria-label, not visible text.
      const buttons = screen
        .getAllByRole('button')
        .filter((b) =>
          ['Reply', 'Reply all', 'Forward', 'Archive', 'Delete', 'Flag'].includes(b.getAttribute('aria-label') ?? ''),
        )
      expect(buttons.map((b) => b.getAttribute('aria-label'))).toEqual([
        'Archive',
        'Delete',
        'Flag',
        'Reply',
        'Reply all',
        'Forward',
      ])
    })

    it('hides Mark unread in Drafts', async () => {
      serve(textMessage('Body.', { subject: 'Hi' }))

      render(
        <MessageView
          accountId="test"
          folder="Work in progress"
          uid={1}
          specialFolders={bothSpecialFolders}
          folders={[
            { name: 'Work in progress', delimiter: '/', attributes: ['\\Drafts'], uidValidity: 1, exists: 1, unseen: 0, uidNext: 1 },
          ]}
        />,
      )

      await waitFor(() => expect(screen.getByText('Body.')).toBeInTheDocument())
      expect(screen.getByRole('button', { name: 'Reply' })).toBeInTheDocument()
      fireEvent.click(screen.getByRole('button', { name: 'More' }))
      await screen.findByRole('menuitem', { name: 'Forward as attachment' })
      expect(screen.queryByRole('button', { name: 'Mark as unread' })).not.toBeInTheDocument()
    })

    it('offers Archive when specialFolders.archive is null: its first use makes the folder', async () => {
      serve(textMessage('Body.', { subject: 'Hi' }))

      render(
        <MessageView
          accountId="test"
          folder="INBOX"
          uid={1}
          specialFolders={{ trash: 'Trash', archive: null }}
        />,
      )

      await waitFor(() => expect(screen.getByText('Body.')).toBeInTheDocument())
      expect(screen.getByRole('button', { name: 'Archive' })).toBeEnabled()
      expect(screen.getByRole('button', { name: 'Delete' })).toBeEnabled()
    })

    it('offers Delete when specialFolders.trash is null: its first use makes Trash', async () => {
      serve(textMessage('Body.', { subject: 'Hi' }))

      render(
        <MessageView
          accountId="test"
          folder="INBOX"
          uid={1}
          specialFolders={{ trash: null, archive: 'Archive' }}
        />,
      )

      await waitFor(() => expect(screen.getByText('Body.')).toBeInTheDocument())
      expect(screen.getByRole('button', { name: 'Delete' })).toBeEnabled()
    })

    it('hides both Archive and Delete when specialFolders is not provided', async () => {
      serve(textMessage('Body.', { subject: 'Hi' }))

      render(<MessageView accountId="test" folder="INBOX" uid={1} />)

      await waitFor(() => expect(screen.getByText('Body.')).toBeInTheDocument())
      expect(screen.queryByRole('button', { name: 'Archive' })).not.toBeInTheDocument()
      expect(screen.queryByRole('button', { name: 'Delete' })).not.toBeInTheDocument()
    })

    it('shows Unarchive instead of Archive when viewing the Archive folder itself, moving the message to INBOX', async () => {
      serve(textMessage('Body.', { subject: 'Hi' }))
      mockedMoveMessage.mockResolvedValueOnce({ newUid: 501 })

      render(
        <MessageView accountId="test" folder="Archive" uid={42} uidValidity={7} specialFolders={bothSpecialFolders} />,
      )

      await waitFor(() => expect(screen.getByText('Body.')).toBeInTheDocument())
      expect(screen.queryByRole('button', { name: 'Archive' })).not.toBeInTheDocument()
      const unarchive = screen.getByRole('button', { name: 'Unarchive' })
      expect(within(unarchive).getByText('Unarchive')).toHaveClass('hidden', 'not-pointer-coarse:@min-[59rem]:inline')
      fireEvent.click(unarchive)

      await waitFor(() => expect(mockedMoveMessage).toHaveBeenCalledWith('test', 'Archive', 42, 'INBOX', 7))
    })

    it('archives the open message via move, calls onMessageMoved, and notifies onFoldersChanged', async () => {
      serve(textMessage('Body.', { subject: 'Hi' }))
      mockedMoveMessage.mockResolvedValueOnce({ newUid: 501 })
      const onMessageMoved = vi.fn()
      const onFoldersChanged = vi.fn()

      render(
        <MessageView
          accountId="test"
          folder="INBOX"
          uid={42}
          uidValidity={7}
          specialFolders={bothSpecialFolders}
          onMessageMoved={onMessageMoved}
          onFoldersChanged={onFoldersChanged}
        />,
      )

      await waitFor(() => expect(screen.getByText('Body.')).toBeInTheDocument())
      fireEvent.click(screen.getByRole('button', { name: 'Archive' }))

      await waitFor(() => expect(mockedMoveMessage).toHaveBeenCalledWith('test', 'INBOX', 42, 'Archive', 7))
      await waitFor(() => expect(onMessageMoved).toHaveBeenCalledWith('INBOX', 42))
      await waitFor(() => expect(onFoldersChanged).toHaveBeenCalled())
    })

    it('reports the move start first and does not show "gone" while its own move is in flight', async () => {
      serve(textMessage('Body.', { subject: 'Hi' }))
      let finishMove: () => void = () => {}
      mockedMoveMessage.mockReturnValueOnce(
        new Promise((resolve) => {
          finishMove = () => resolve({ newUid: 501 })
        }),
      )
      const onMoveStart = vi.fn()
      const props = {
        accountId: 'test',
        folder: 'INBOX',
        uid: 42,
        specialFolders: bothSpecialFolders,
        onMoveStart,
      }

      const { rerender } = render(<MessageView {...props} />)
      await waitFor(() => expect(screen.getByText('Body.')).toBeInTheDocument())
      fireEvent.click(screen.getByRole('button', { name: 'Delete' }))
      expect(onMoveStart).toHaveBeenCalledWith('INBOX', 42)

      rerender(<MessageView {...props} gone />)
      expect(screen.queryByText('Message removed')).not.toBeInTheDocument()

      finishMove()
      await waitFor(() => expect(screen.getByText('Message removed')).toBeInTheDocument())
    })

    it('deletes (moves to trash) the open message via move', async () => {
      serve(textMessage('Body.', { subject: 'Hi' }))
      mockedMoveMessage.mockResolvedValueOnce({ newUid: 501 })
      const onMessageMoved = vi.fn()

      render(
        <MessageView
          accountId="test"
          folder="INBOX"
          uid={42}
          uidValidity={7}
          specialFolders={bothSpecialFolders}
          onMessageMoved={onMessageMoved}
        />,
      )

      await waitFor(() => expect(screen.getByText('Body.')).toBeInTheDocument())
      fireEvent.click(screen.getByRole('button', { name: 'Delete' }))

      await waitFor(() => expect(mockedMoveMessage).toHaveBeenCalledWith('test', 'INBOX', 42, 'Trash', 7))
      await waitFor(() => expect(onMessageMoved).toHaveBeenCalledWith('INBOX', 42))
    })

    it('marks the open message unread via PATCH flags and notifies onFoldersChanged', async () => {
      serve(textMessage('Body.', { subject: 'Hi' }))
      mockedSetMessageFlags.mockResolvedValueOnce(undefined)
      const onFoldersChanged = vi.fn()

      render(
        <MessageView
          accountId="test"
          folder="INBOX"
          uid={42}
          uidValidity={7}
          specialFolders={bothSpecialFolders}
          onFoldersChanged={onFoldersChanged}
        />,
      )

      await waitFor(() => expect(screen.getByText('Body.')).toBeInTheDocument())
      fireEvent.click(await screen.findByRole('button', { name: 'Mark as unread' }))

      await waitFor(() =>
        expect(mockedSetMessageFlags).toHaveBeenCalledWith('test', 'INBOX', 42, [], ['\\Seen'], 7),
      )
      await waitFor(() => expect(onFoldersChanged).toHaveBeenCalled())
    })

    it('a 409 uid_validity_changed shows the error and reports it once', async () => {
      serve(textMessage('Body.', { subject: 'Hi' }))
      const { ApiError } = await import('@/lib/api')
      mockedMoveMessage.mockRejectedValueOnce(
        new ApiError({ status: 409, code: 'uid_validity_changed', message: 'folder changed; reload' }),
      )
      const onUidValidityChanged = vi.fn()
      const onMessageMoved = vi.fn()

      render(
        <MessageView
          accountId="test"
          folder="INBOX"
          uid={42}
          uidValidity={7}
          specialFolders={bothSpecialFolders}
          onMessageMoved={onMessageMoved}
          onUidValidityChanged={onUidValidityChanged}
        />,
      )

      await waitFor(() => expect(screen.getByText('Body.')).toBeInTheDocument())
      fireEvent.click(screen.getByRole('button', { name: 'Archive' }))

      expect(await screen.findByText('Folder changed')).toBeInTheDocument()
      expect(onUidValidityChanged).toHaveBeenCalledTimes(1)
      expect(onMessageMoved).not.toHaveBeenCalled()
    })

    it('renders a distinct message for imap_unavailable action failures', async () => {
      serve(textMessage('Body.', { subject: 'Hi' }))
      const { ApiError } = await import('@/lib/api')
      mockedMoveMessage.mockRejectedValueOnce(
        new ApiError({ status: 502, code: 'imap_unavailable', message: 'x' }),
      )

      render(<MessageView accountId="test" folder="INBOX" uid={42} specialFolders={bothSpecialFolders} />)

      await waitFor(() => expect(screen.getByText('Body.')).toBeInTheDocument())
      fireEvent.click(screen.getByRole('button', { name: 'Archive' }))

      await waitFor(() => expect(screen.getByText(/^Server unreachable$/)).toBeInTheDocument())
    })

    it('renders a distinct message for reauth_required action failures', async () => {
      serve(textMessage('Body.', { subject: 'Hi' }))
      const { ApiError } = await import('@/lib/api')
      mockedSetMessageFlags.mockRejectedValueOnce(
        new ApiError({ status: 409, code: 'reauth_required', message: 'x' }),
      )

      render(<MessageView accountId="test" folder="INBOX" uid={42} specialFolders={bothSpecialFolders} />)

      await waitFor(() => expect(screen.getByText('Body.')).toBeInTheDocument())
      fireEvent.click(await screen.findByRole('button', { name: 'Mark as unread' }))

      await waitFor(() => expect(screen.getByText(/password changed/i)).toBeInTheDocument())
    })
  })

  describe('bottom message', () => {
    async function openArchived(props: Partial<ComponentProps<typeof MessageView>> = {}) {
      serve(textMessage('Body.', { subject: 'Hi' }))
      render(
        <MessageView
          accountId="test"
          folder="INBOX"
          uid={42}
          uidValidity={7}
          specialFolders={bothSpecialFolders}
          {...props}
        />,
      )
      await waitFor(() => expect(screen.getByText('Body.')).toBeInTheDocument())
    }

    it('archive says "Archived" with an Undo that moves the message back by its new UID', async () => {
      mockedMoveMessage
        .mockResolvedValueOnce({ newUid: 501, uidValidity: 9 })
        .mockResolvedValueOnce({ newUid: 77, uidValidity: 7 })
      const onMessageRestored = vi.fn()
      const onFoldersChanged = vi.fn()
      await openArchived({ onMessageRestored, onFoldersChanged })

      fireEvent.click(screen.getByRole('button', { name: 'Archive' }))
      const message = await findBottomMessage('status')
      expect(message).toHaveTextContent(/^Archived/)
      expect(screen.queryByRole('alert')).not.toBeInTheDocument()

      fireEvent.click(within(message).getByRole('button', { name: 'Undo' }))
      await waitFor(() => expect(mockedMoveMessage).toHaveBeenLastCalledWith('test', 'Archive', 501, 'INBOX', 9))
      await waitFor(() => expect(onMessageRestored).toHaveBeenCalledWith('INBOX', 42, 77, 7))
      expect(onFoldersChanged).toHaveBeenCalledTimes(2)
      await waitFor(() => expect(screen.queryByText('Archived')).not.toBeInTheDocument())
    })

    it('unarchive says "Moved to Inbox" and delete says "Deleted"', async () => {
      mockedMoveMessage.mockResolvedValue({ newUid: 501, uidValidity: 9 })
      serve(textMessage('Body.', { subject: 'Hi' }))
      const { unmount } = render(
        <MessageView accountId="test" folder="Archive" uid={42} specialFolders={bothSpecialFolders} />,
      )
      await waitFor(() => expect(screen.getByText('Body.')).toBeInTheDocument())
      fireEvent.click(screen.getByRole('button', { name: 'Unarchive' }))
      expect(await findBottomMessage('status')).toHaveTextContent(/^Moved to Inbox/)
      unmount()

      await openArchived()
      fireEvent.click(screen.getByRole('button', { name: 'Delete' }))
      const deleted = await findBottomMessage('status')
      expect(deleted).toHaveTextContent(/^Deleted/)
      expect(within(deleted).getByRole('button', { name: 'Undo' })).toBeInTheDocument()
    })

    it('offers no Undo when the server reports no new UID', async () => {
      mockedMoveMessage.mockResolvedValueOnce({ newUid: null })
      await openArchived()

      fireEvent.click(screen.getByRole('button', { name: 'Archive' }))
      const message = await findBottomMessage('status')
      expect(message).toHaveTextContent(/^Archived/)
      expect(within(message).queryByRole('button', { name: 'Undo' })).not.toBeInTheDocument()
    })

    it('a failed Undo is a danger message with Retry, but none once the message is gone', async () => {
      const { ApiError } = await import('@/lib/api')
      mockedMoveMessage
        .mockResolvedValueOnce({ newUid: 501, uidValidity: 9 })
        .mockRejectedValueOnce(new ApiError({ status: 502, code: 'imap_unavailable', message: 'x' }))
        .mockRejectedValueOnce(new ApiError({ status: 404, code: 'not_found', message: 'x' }))
      const onMessageRestored = vi.fn()
      await openArchived({ onMessageRestored })

      fireEvent.click(screen.getByRole('button', { name: 'Archive' }))
      fireEvent.click(within(await findBottomMessage('status')).getByRole('button', { name: 'Undo' }))
      const failed = await findBottomMessage('alert')
      expect(failed).toHaveTextContent(/^Server unreachable/)

      fireEvent.click(within(failed).getByRole('button', { name: 'Retry' }))
      await waitFor(() => expect(mockedMoveMessage).toHaveBeenCalledTimes(3))
      expect(mockedMoveMessage).toHaveBeenLastCalledWith('test', 'Archive', 501, 'INBOX', 9)
      const gone = await waitFor(() => {
        const message = bottomMessage('alert')
        expect(message).toHaveTextContent(/^Message not found/)
        return message
      })
      expect(within(gone).queryByRole('button', { name: 'Retry' })).not.toBeInTheDocument()
      expect(onMessageRestored).not.toHaveBeenCalled()
    })

    describe('Z while the move is in flight', () => {
      let undoKey: UndoKey | null = null
      function UndoKeyCapture() {
        undoKey = useUndoKey()
        return null
      }

      function deferred<T>() {
        let resolve!: (value: T) => void
        let reject!: (reason: unknown) => void
        const promise = new Promise<T>((res, rej) => {
          resolve = res
          reject = rej
        })
        return { promise, resolve, reject }
      }

      async function openWithKey(props: Partial<ComponentProps<typeof MessageView>> = {}) {
        serve(textMessage('Body.', { subject: 'Hi' }))
        render(
          <>
            <UndoKeyCapture />
            <MessageView
              accountId="test"
              folder="INBOX"
              uid={42}
              uidValidity={7}
              specialFolders={bothSpecialFolders}
              {...props}
            />
          </>,
        )
        await waitFor(() => expect(screen.getByText('Body.')).toBeInTheDocument())
      }

      function pressZ(): boolean {
        let handled = false
        act(() => {
          handled = undoKey?.undoCurrent() ?? false
        })
        return handled
      }

      it('undoes once the reply arrives, and the message stays busy until the undo succeeds', async () => {
        const move = deferred<{ newUid: number; uidValidity: number }>()
        const undo = deferred<{ newUid: number; uidValidity: number }>()
        mockedMoveMessage.mockReturnValueOnce(move.promise).mockReturnValueOnce(undo.promise)
        const onMessageRestored = vi.fn()
        await openWithKey({ onMessageRestored })

        fireEvent.click(screen.getByRole('button', { name: 'Archive' }))
        await waitFor(() => expect(mockedMoveMessage).toHaveBeenCalledTimes(1))
        expect(pressZ()).toBe(true)
        expect(mockedMoveMessage).toHaveBeenCalledTimes(1)

        await act(async () => {
          move.resolve({ newUid: 501, uidValidity: 9 })
        })

        await waitFor(() => expect(mockedMoveMessage).toHaveBeenCalledTimes(2))
        expect(mockedMoveMessage).toHaveBeenLastCalledWith('test', 'Archive', 501, 'INBOX', 9)
        const message = bottomMessage('status')
        expect(message).toHaveTextContent(/^Archived/)
        const button = within(message).getByRole('button', { name: 'Undo' })
        expect(button).toBeDisabled()
        expect(button).toHaveAttribute('aria-busy', 'true')
        // Z again while the undo runs does nothing more.
        expect(pressZ()).toBe(false)

        await act(async () => {
          undo.resolve({ newUid: 77, uidValidity: 7 })
        })

        await waitFor(() => expect(screen.queryByText('Archived')).not.toBeInTheDocument())
        expect(onMessageRestored).toHaveBeenCalledWith('INBOX', 42, 77, 7)
        expect(mockedMoveMessage).toHaveBeenCalledTimes(2)
      })

      it('shows a failed undo as danger with Retry, which also waits for its reply', async () => {
        const { ApiError } = await import('@/lib/api')
        const move = deferred<{ newUid: number; uidValidity: number }>()
        const retry = deferred<{ newUid: number; uidValidity: number }>()
        mockedMoveMessage
          .mockReturnValueOnce(move.promise)
          .mockRejectedValueOnce(new ApiError({ status: 502, code: 'imap_unavailable', message: 'x' }))
          .mockReturnValueOnce(retry.promise)
        const onMessageRestored = vi.fn()
        await openWithKey({ onMessageRestored })

        fireEvent.click(screen.getByRole('button', { name: 'Archive' }))
        await waitFor(() => expect(mockedMoveMessage).toHaveBeenCalledTimes(1))
        expect(pressZ()).toBe(true)
        await act(async () => {
          move.resolve({ newUid: 501, uidValidity: 9 })
        })

        const failed = await findBottomMessage('alert')
        expect(failed).toHaveAttribute('data-tone', 'danger')
        expect(failed).toHaveTextContent(/^Server unreachable/)
        expect(screen.queryByText('Archived')).not.toBeInTheDocument()

        fireEvent.click(within(failed).getByRole('button', { name: 'Retry' }))
        await waitFor(() => expect(mockedMoveMessage).toHaveBeenCalledTimes(3))
        expect(mockedMoveMessage).toHaveBeenLastCalledWith('test', 'Archive', 501, 'INBOX', 9)
        const waiting = bottomMessage('alert')
        expect(waiting).toHaveTextContent(/^Server unreachable/)
        expect(within(waiting).getByRole('button', { name: 'Retry' })).toBeDisabled()
        expect(within(waiting).getByRole('button', { name: 'Retry' })).toHaveAttribute('aria-busy', 'true')
        expect(onMessageRestored).not.toHaveBeenCalled()

        await act(async () => {
          retry.resolve({ newUid: 78, uidValidity: 7 })
        })

        await waitFor(() => expect(screen.queryByText(/^Server unreachable/)).not.toBeInTheDocument())
        expect(onMessageRestored).toHaveBeenCalledWith('INBOX', 42, 78, 7)
      })

      it('a Z pressed after the reply runs the shown Undo as before', async () => {
        mockedMoveMessage
          .mockResolvedValueOnce({ newUid: 501, uidValidity: 9 })
          .mockResolvedValueOnce({ newUid: 77, uidValidity: 7 })
        await openWithKey()

        fireEvent.click(screen.getByRole('button', { name: 'Archive' }))
        await findBottomMessage('status')
        expect(pressZ()).toBe(true)

        await waitFor(() => expect(mockedMoveMessage).toHaveBeenLastCalledWith('test', 'Archive', 501, 'INBOX', 9))
      })

      it('a Z for a move that failed does nothing more', async () => {
        const { ApiError } = await import('@/lib/api')
        const move = deferred<{ newUid: number; uidValidity: number }>()
        mockedMoveMessage.mockReturnValueOnce(move.promise)
        await openWithKey()

        fireEvent.click(screen.getByRole('button', { name: 'Archive' }))
        await waitFor(() => expect(mockedMoveMessage).toHaveBeenCalledTimes(1))
        expect(pressZ()).toBe(true)
        await act(async () => {
          move.reject(new ApiError({ status: 502, code: 'imap_unavailable', message: 'x' }))
        })

        expect(await findBottomMessage('alert')).toHaveTextContent(/^Server unreachable/)
        expect(mockedMoveMessage).toHaveBeenCalledTimes(1)
        expect(pressZ()).toBe(false)
      })
    })

    it('a failed archive, delete or mark unread is a danger bottom message, not inline', async () => {
      const { ApiError } = await import('@/lib/api')
      mockedMoveMessage
        .mockRejectedValueOnce(new ApiError({ status: 502, code: 'imap_unavailable', message: 'x' }))
        .mockRejectedValueOnce(new ApiError({ status: 404, code: 'not_found', message: 'x' }))
      mockedSetMessageFlags.mockRejectedValueOnce(new ApiError({ status: 409, code: 'conflict', message: '' }))
      await openArchived()

      fireEvent.click(screen.getByRole('button', { name: 'Archive' }))
      expect(await findBottomMessage('alert')).toHaveTextContent(/^Server unreachable/)

      fireEvent.click(screen.getByRole('button', { name: 'Delete' }))
      await waitFor(() => expect(bottomMessage('alert')).toHaveTextContent(/^Message not found/))

      fireEvent.click(await screen.findByRole('button', { name: 'Mark as unread' }))
      await waitFor(() =>
        expect(bottomMessage('alert')).toHaveTextContent(/^Something went wrong performing that action$/),
      )
      expect(screen.getAllByRole('alert')).toHaveLength(1)
    })

    it('a failed attachment download is a danger bottom message naming it', async () => {
      serve(textMessage('Body.', {}, [attachment('2', 'application/zip', 'report.zip')]))
      mockedDownloadAuthorizedFile.mockRejectedValueOnce(new Error('network error'))
      vi.spyOn(console, 'warn').mockImplementation(() => {})
      render(<MessageView accountId="test" folder="INBOX" uid={42} />)

      fireEvent.click(await screen.findByRole('button', { name: 'Download report.zip' }))
      expect(await findBottomMessage('alert')).toHaveTextContent(/^Couldn't download "report\.zip"/)
    })

    it('a failed attachment open closes its tab and is a danger bottom message naming it', async () => {
      serve(textMessage('Body.', {}, [{ ...attachment('2', 'application/pdf', 'report.pdf'), status: 500 }]))
      vi.spyOn(console, 'warn').mockImplementation(() => {})
      const { tab } = stubWindowOpen()
      render(<MessageView accountId="test" folder="INBOX" uid={42} />)

      fireEvent.click(await screen.findByRole('button', { name: 'Open report.pdf' }))
      expect(await findBottomMessage('alert')).toHaveTextContent(/^Couldn't open "report\.pdf"/)
      expect(tab.close).toHaveBeenCalled()
    })

    it('a failed print is a danger bottom message', async () => {
      serve(textMessage('Body.', { subject: 'Hello' }))
      render(<MessageView accountId="test" folder="INBOX" uid={42} />)
      await waitFor(() => expect(screen.getByText('Body.')).toBeInTheDocument())

      const appendChild = document.body.appendChild.bind(document.body)
      const spy = vi.spyOn(document.body, 'appendChild').mockImplementation(<T extends Node>(node: T): T => {
        const appended = appendChild(node)
        if (node instanceof HTMLIFrameElement) Object.defineProperty(node, 'contentWindow', { value: null })
        return appended
      })
      fireEvent.click(screen.getByRole('button', { name: 'More' }))
      fireEvent.click(await screen.findByRole('menuitem', { name: /print/i }))
      spy.mockRestore()

      expect(await findBottomMessage('alert')).toHaveTextContent(/^Couldn't print this message/)
    })

    it('a body load error stays inline in the pane', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(
        jsonErrorResponse(502, { error: 'imap_unavailable', message: 'down' }),
      )
      render(<MessageView accountId="test" folder="INBOX" uid={42} />)

      const alert = await screen.findByRole('alert')
      await waitFor(() => expect(alert).toHaveTextContent('Server unreachable'))
      expect(within(alert).queryByRole('button', { name: 'Dismiss' })).not.toBeInTheDocument()
    })
  })

  describe('reply pre-fill', () => {
    it('calls onReply with To (sender), a Re:-prefixed subject, and a quoted plain-text body', async () => {
      serve(textMessage('Original line one.\nOriginal line two.', { from: 'sender@example.com', subject: 'Hello' }))
      const onReply = vi.fn()

      render(
        <MessageView
          accountId="test"
          folder="INBOX"
          uid={1}
          envelope={{
            from: [{ name: '', mailbox: 'sender', host: 'example.com', email: 'sender@example.com' }],
            to: [{ name: '', mailbox: 'me', host: 'example.com', email: 'me@example.com' }],
            subject: 'Hello',
            date: '2026-07-24T10:00:00Z',
          }}
          onReply={onReply}
        />,
      )

      await waitFor(() => expect(screen.getByText(/Original line one\./)).toBeInTheDocument())
      fireEvent.click(screen.getByRole('button', { name: 'Reply' }))

      await waitFor(() => expect(onReply).toHaveBeenCalledTimes(1))
      const initialValues = onReply.mock.calls[0][0]
      expect(initialValues.to).toBe('sender@example.com')
      expect(initialValues.subject).toBe('Re: Hello')
      expect(initialValues.body).toContain('sender@example.com wrote:')
      expect(initialValues.body).toContain('> Original line one.')
      expect(initialValues.body).toContain('> Original line two.')
      // Formatted compose folds the same quote: the attribution above, the
      // `> ` lines as plain compose writes them, no HTML.
      expect(initialValues.quote).toMatchObject({ html: '', header: expect.stringContaining('sender@example.com wrote:') })
      expect(initialValues.body).toBe(`\n\n${initialValues.quote.header}\n${initialValues.quote.text}`)
    })

    it('does not double-prefix an already-"Re:" subject', async () => {
      serve(textMessage('Body.', { subject: 'Re: Hello' }))
      const onReply = vi.fn()

      render(<MessageView accountId="test" folder="INBOX" uid={1} onReply={onReply} />)

      await waitFor(() => expect(screen.getByText('Body.')).toBeInTheDocument())
      fireEvent.click(screen.getByRole('button', { name: 'Reply' }))

      await waitFor(() => expect(onReply).toHaveBeenCalledTimes(1))
      expect(onReply.mock.calls[0][0].subject).toBe('Re: Hello')
    })
  })

  describe('reply-all pre-fill', () => {
    it('composes Cc from To+Cc, excluding the account’s own address when imapUsername matches', async () => {
      serve(textMessage('Body.', { subject: 'Hello' }))
      const onReply = vi.fn()

      render(
        <MessageView
          accountId="test"
          folder="INBOX"
          uid={1}
          ownAddresses={['me@example.com']}
          envelope={{
            from: [{ name: '', mailbox: 'sender', host: 'example.com', email: 'sender@example.com' }],
            to: [
              { name: '', mailbox: 'me', host: 'example.com', email: 'me@example.com' },
              { name: 'Bob', mailbox: 'bob', host: 'example.com', email: 'bob@example.com' },
            ],
            cc: [{ name: '', mailbox: 'carol', host: 'example.com', email: 'carol@example.com' }],
            subject: 'Hello',
            date: '2026-07-24T10:00:00Z',
          }}
          onReply={onReply}
        />,
      )

      await waitFor(() => expect(screen.getByText('Body.')).toBeInTheDocument())
      fireEvent.click(screen.getByRole('button', { name: 'Reply all' }))

      await waitFor(() => expect(onReply).toHaveBeenCalledTimes(1))
      const initialValues = onReply.mock.calls[0][0]
      expect(initialValues.to).toBe('sender@example.com')
      expect(initialValues.cc).toBe('Bob <bob@example.com>, carol@example.com')
      expect(initialValues.subject).toBe('Re: Hello')
    })

    it('includes every original recipient when imapUsername matches none of them', async () => {
      serve(textMessage('Body.', { subject: 'Hello' }))
      const onReply = vi.fn()

      render(
        <MessageView
          accountId="test"
          folder="INBOX"
          uid={1}
          ownAddresses={['someone-else@example.com']}
          envelope={{
            from: [{ name: '', mailbox: 'sender', host: 'example.com', email: 'sender@example.com' }],
            to: [{ name: '', mailbox: 'me', host: 'example.com', email: 'me@example.com' }],
            cc: [],
            subject: 'Hello',
            date: '2026-07-24T10:00:00Z',
          }}
          onReply={onReply}
        />,
      )

      await waitFor(() => expect(screen.getByText('Body.')).toBeInTheDocument())
      fireEvent.click(screen.getByRole('button', { name: 'Reply all' }))

      await waitFor(() => expect(onReply).toHaveBeenCalledTimes(1))
      expect(onReply.mock.calls[0][0].cc).toBe('me@example.com')
    })

    it('behaves like Reply (no Cc) when the message has no other recipients', async () => {
      serve(textMessage('Body.', { subject: 'Hello' }))
      const onReply = vi.fn()

      render(
        <MessageView
          accountId="test"
          folder="INBOX"
          uid={1}
          ownAddresses={['me@example.com']}
          envelope={{
            from: [{ name: '', mailbox: 'sender', host: 'example.com', email: 'sender@example.com' }],
            to: [{ name: '', mailbox: 'me', host: 'example.com', email: 'me@example.com' }],
            cc: [],
            subject: 'Hello',
            date: '2026-07-24T10:00:00Z',
          }}
          onReply={onReply}
        />,
      )

      await waitFor(() => expect(screen.getByText('Body.')).toBeInTheDocument())
      fireEvent.click(screen.getByRole('button', { name: 'Reply all' }))

      await waitFor(() => expect(onReply).toHaveBeenCalledTimes(1))
      expect(onReply.mock.calls[0][0].cc).toBeUndefined()
    })
  })

  describe('forward pre-fill', () => {
    const pdfBytes = new Uint8Array([0x25, 0x50, 0x44, 0x46, 0x00, 0xff, 0x80])

    function withAttachments(...more: FakePart[]): FakeMessage {
      return textMessage('Original body.', { subject: 'Hello' }, more)
    }

    async function forward() {
      await waitFor(() => expect(screen.getByText('Original body.')).toBeInTheDocument())
      fireEvent.click(screen.getByRole('button', { name: 'Forward' }))
    }

    it('prefixes "Fwd:", quotes the original message, and fetches each attachment by its part path as a File', async () => {
      serve({
        ...withAttachments(attachment('2', 'application/pdf', 'report.pdf', pdfBytes), attachment('3', 'image/png', undefined, 'png')),
        uidValidity: 7,
      })
      const onReply = vi.fn()

      render(<MessageView accountId="test" folder="INBOX" uid={1} uidValidity={7} onReply={onReply} />)
      await forward()

      await waitFor(() => expect(onReply).toHaveBeenCalledTimes(1))
      const initialValues = onReply.mock.calls[0][0]
      expect(initialValues.subject).toBe('Fwd: Hello')
      expect(initialValues.body).toContain('Forwarded message')
      expect(initialValues.body).toContain('Original body.')
      expect(initialValues.attachments).toHaveLength(2)
      const [pdf, png] = initialValues.attachments as File[]
      expect(pdf.name).toBe('report.pdf')
      expect(pdf.type).toBe('application/pdf')
      expect(new Uint8Array(await pdf.arrayBuffer())).toEqual(pdfBytes)
      expect(png.name).toBe('attachment.png')
      expect(png.type).toBe('image/png')
      expect(vi.mocked(fetch).mock.calls.map(([input]) => String(input))).toEqual([
        `${BASE}/INBOX/messages/1/structure?uidValidity=7`,
        `${BASE}/INBOX/messages/1/parts/1?uidValidity=7`,
        `${BASE}/INBOX/messages/1/parts/2?uidValidity=7`,
        `${BASE}/INBOX/messages/1/parts/3?uidValidity=7`,
      ])
    })

    it('carries an embedded image the HTML does not reference, and not the referenced one', async () => {
      serve({
        headers: { subject: 'Hello' },
        text: '1',
        html: '2',
        parts: [
          textPart('1', 'Original body.'),
          htmlPart('2', '<p>Original body.</p><img src="cid:logo@example.com">'),
          inlineImage('3', 'logo@example.com', { filename: 'logo.png' }),
          inlineImage('4', 'pasted@example.com', { filename: 'pasted.png' }),
        ],
      })
      const onReply = vi.fn()

      render(<MessageView accountId="test" folder="INBOX" uid={1} onReply={onReply} />)
      await screen.findByRole('button', { name: 'Open pasted.png' })
      fireEvent.click(screen.getByRole('button', { name: 'Forward' }))

      await waitFor(() => expect(onReply).toHaveBeenCalledTimes(1))
      const initialValues = onReply.mock.calls[0][0]
      expect((initialValues.attachments as File[]).map((file) => file.name)).toEqual(['pasted.png'])
      // Quotes the text part, fetched for the forward.
      expect(initialValues.body).toContain('Original body.')
      expect(requested()).toEqual(['structure', 'parts/2', 'parts/3', 'parts/1', 'parts/4'])
    })

    it('never fetches the whole message', async () => {
      serve(withAttachments(attachment('2', 'application/pdf', 'report.pdf')))
      const onReply = vi.fn()

      render(<MessageView accountId="test" folder="INBOX" uid={1} onReply={onReply} />)
      await forward()

      await waitFor(() => expect(onReply).toHaveBeenCalledTimes(1))
      expect(requested()).not.toContain('parts/-')
    })

    it('warns in the bottom message but still forwards when an attachment part is missing', async () => {
      serve(withAttachments({ ...attachment('2', 'application/pdf', 'report.pdf'), status: 404 }))
      vi.spyOn(console, 'warn').mockImplementation(() => {})
      const onReply = vi.fn()

      render(<MessageView accountId="test" folder="INBOX" uid={1} onReply={onReply} />)
      await forward()

      await waitFor(() => expect(onReply).toHaveBeenCalledTimes(1))
      expect(onReply.mock.calls[0][0].attachments).toHaveLength(0)
      const message = await findBottomMessage('alert')
      expect(message).toHaveAttribute('data-tone', 'warning')
      expect(message).toHaveTextContent(/^Couldn't include "report\.pdf"/)
    })

    it('several failed attachments give one warning for the forward', async () => {
      serve(
        withAttachments(
          { ...attachment('2', 'application/pdf', 'report.pdf'), status: 500 },
          { ...attachment('3', 'image/png', 'photo.png'), status: 404 },
        ),
      )
      vi.spyOn(console, 'warn').mockImplementation(() => {})
      const onReply = vi.fn()

      render(<MessageView accountId="test" folder="INBOX" uid={1} onReply={onReply} />)
      await forward()

      await waitFor(() => expect(onReply).toHaveBeenCalledTimes(1))
      const message = await findBottomMessage('alert')
      expect(message).toHaveAttribute('data-tone', 'warning')
      expect(message).toHaveTextContent(/^Couldn't include 2 attachments/)
    })

    it('Forward is disabled until the message finishes loading', async () => {
      vi.mocked(fetch).mockImplementation(() => new Promise(() => {})) // never resolves
      render(<MessageView accountId="test" folder="INBOX" uid={1} />)

      expect(screen.getByRole('button', { name: 'Forward' })).toBeDisabled()
    })
  })

  describe('download', () => {
    it('downloads the whole-message endpoint via downloadAuthorizedFile (not a bare href)', async () => {
      serve(textMessage('Body.', { subject: 'Hello' }))
      mockedDownloadAuthorizedFile.mockResolvedValueOnce(undefined)

      render(<MessageView accountId="test" folder="INBOX" uid={42} />)

      await waitFor(() => expect(screen.getByText('Body.')).toBeInTheDocument())
      fireEvent.click(screen.getByRole('button', { name: 'More' }))
      fireEvent.click(await screen.findByRole('menuitem', { name: /download/i }))

      expect(mockedDownloadAuthorizedFile).toHaveBeenCalledWith(
        `${import.meta.env.VITE_API_BASE_URL}/api/v1/accounts/test/folders/INBOX/messages/42/parts/-`,
        'Hello.eml',
      )
    })

    it('shows a notice when the download fails', async () => {
      serve(textMessage('Body.', { subject: 'Hello' }))
      mockedDownloadAuthorizedFile.mockRejectedValueOnce(new Error('network error'))

      render(<MessageView accountId="test" folder="INBOX" uid={42} />)

      await waitFor(() => expect(screen.getByText('Body.')).toBeInTheDocument())
      fireEvent.click(screen.getByRole('button', { name: 'More' }))
      fireEvent.click(await screen.findByRole('menuitem', { name: /download/i }))

      expect(await findBottomMessage('alert')).toHaveTextContent(/^Couldn't download this message/)
    })
  })

  describe('print', () => {
    afterEach(() => {
      vi.restoreAllMocks()
    })

    it('prints from a hidden iframe in the page, opening no window, and removes it afterwards', async () => {
      serve(textMessage('Body.', { subject: 'Hello' }))
      const open = vi.spyOn(window, 'open')
      const printed: string[] = []
      const appendChild = document.body.appendChild.bind(document.body)
      vi.spyOn(document.body, 'appendChild').mockImplementation(<T extends Node>(node: T): T => {
        const appended = appendChild(node)
        if (node instanceof HTMLIFrameElement && node.contentWindow) {
          const doc = node.contentDocument
          node.contentWindow.print = vi.fn(() => {
            printed.push(doc?.body.textContent ?? '')
          })
        }
        return appended
      })

      render(<MessageView accountId="test" folder="INBOX" uid={1} />)

      await waitFor(() => expect(screen.getByText('Body.')).toBeInTheDocument())
      fireEvent.click(screen.getByRole('button', { name: 'More' }))
      fireEvent.click(await screen.findByRole('menuitem', { name: /print/i }))

      expect(open).not.toHaveBeenCalled()
      expect(printed).toHaveLength(1)
      expect(printed[0]).toContain('Hello')
      expect(printed[0]).toContain('Body.')
      expect(screen.queryByRole('alert')).not.toBeInTheDocument()

      const frame = document.querySelector<HTMLIFrameElement>('iframe[data-print-frame]')
      expect(frame?.contentWindow).toBeTruthy()
      frame?.contentWindow?.dispatchEvent(new Event('afterprint'))
      expect(document.querySelector('iframe[data-print-frame]')).toBeNull()
    })
  })

  describe('copy to folder and permanent delete', () => {
    it('always shows Copy to in the overflow menu, regardless of the open folder', async () => {
      serve(textMessage('Body.', { subject: 'Hi' }))

      render(
        <MessageView accountId="test" folder="INBOX" uid={1} specialFolders={bothSpecialFolders} folders={allFolders} />,
      )

      await waitFor(() => expect(screen.getByText('Body.')).toBeInTheDocument())
      fireEvent.click(moreButton('message'))
      expect(await screen.findByRole('menuitem', { name: 'Copy to' })).toBeInTheDocument()
    })

    it('copies the message to the folder picked from Copy to', async () => {
      serve(textMessage('Body.', { subject: 'Hi' }))
      mockedCopyMessage.mockResolvedValueOnce({ newUid: 99 })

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
      fireEvent.click(moreButton('message'))
      fireEvent.click(await screen.findByRole('menuitem', { name: 'Copy to' }))
      fireEvent.click(await screen.findByRole('menuitem', { name: 'Receipts' }))

      await waitFor(() => expect(mockedCopyMessage).toHaveBeenCalledWith('test', 'INBOX', 42, 'Receipts', 7))
    })

    it('hides "Delete forever…" when the open folder is not Trash', async () => {
      serve(textMessage('Body.', { subject: 'Hi' }))

      render(
        <MessageView accountId="test" folder="INBOX" uid={1} specialFolders={bothSpecialFolders} folders={allFolders} />,
      )

      await waitFor(() => expect(screen.getByText('Body.')).toBeInTheDocument())
      expect(screen.getByRole('button', { name: 'Delete' })).toBeInTheDocument()
      expect(screen.queryByRole('button', { name: 'Delete forever…' })).not.toBeInTheDocument()
    })

    it('shows "Delete forever…" behind a confirmation when viewing Trash, and does nothing on cancel', async () => {
      serve(textMessage('Body.', { subject: 'Hi' }))

      render(<MessageView accountId="test" folder="Trash" uid={1} specialFolders={bothSpecialFolders} />)

      await waitFor(() => expect(screen.getByText('Body.')).toBeInTheDocument())
      fireEvent.click(screen.getByRole('button', { name: 'Delete forever…' }))

      expect(await screen.findByText('Delete this message forever?')).toBeInTheDocument()
      fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))

      await waitFor(() =>
        expect(screen.queryByText('Delete this message forever?')).not.toBeInTheDocument(),
      )
      expect(mockedPermanentlyDeleteMessage).not.toHaveBeenCalled()
    })

    it('Delete forever… in Trash asks first, and never moves the message to Trash', async () => {
      serve(textMessage('Body.', { subject: 'Hi' }))
      mockedPermanentlyDeleteMessage.mockResolvedValueOnce(undefined)

      render(<MessageView accountId="test" folder="Trash" uid={42} uidValidity={3} specialFolders={bothSpecialFolders} />)

      await waitFor(() => expect(screen.getByText('Body.')).toBeInTheDocument())
      expect(screen.queryByRole('button', { name: 'Delete' })).not.toBeInTheDocument()
      fireEvent.click(screen.getByRole('button', { name: 'Delete forever…' }))
      fireEvent.click(await screen.findByRole('button', { name: 'Delete forever' }))

      await waitFor(() => expect(mockedPermanentlyDeleteMessage).toHaveBeenCalledWith('test', 42, 3))
      expect(mockedMoveMessage).not.toHaveBeenCalled()
    })

    it('permanently deletes the open message on confirm and notifies onMessageMoved/onFoldersChanged', async () => {
      serve(textMessage('Body.', { subject: 'Hi' }))
      mockedPermanentlyDeleteMessage.mockResolvedValueOnce(undefined)
      const onMessageMoved = vi.fn()
      const onFoldersChanged = vi.fn()

      render(
        <MessageView
          accountId="test"
          folder="Trash"
          uid={42}
          uidValidity={3}
          specialFolders={bothSpecialFolders}
          onMessageMoved={onMessageMoved}
          onFoldersChanged={onFoldersChanged}
        />,
      )

      await waitFor(() => expect(screen.getByText('Body.')).toBeInTheDocument())
      fireEvent.click(screen.getByRole('button', { name: 'Delete forever…' }))
      fireEvent.click(await screen.findByRole('button', { name: 'Delete forever' }))

      await waitFor(() => expect(mockedPermanentlyDeleteMessage).toHaveBeenCalledWith('test', 42, 3))
      await waitFor(() => expect(onMessageMoved).toHaveBeenCalledWith('Trash', 42))
      await waitFor(() => expect(onFoldersChanged).toHaveBeenCalled())
    })

    it('surfaces a permanent-delete failure inline and keeps the confirmation open', async () => {
      serve(textMessage('Body.', { subject: 'Hi' }))
      const { ApiError } = await import('@/lib/api')
      mockedPermanentlyDeleteMessage.mockRejectedValueOnce(
        new ApiError({ status: 502, code: 'imap_unavailable', message: 'down' }),
      )

      render(<MessageView accountId="test" folder="Trash" uid={42} specialFolders={bothSpecialFolders} />)

      await waitFor(() => expect(screen.getByText('Body.')).toBeInTheDocument())
      fireEvent.click(screen.getByRole('button', { name: 'Delete forever…' }))
      fireEvent.click(await screen.findByRole('button', { name: 'Delete forever' }))

      const dialog = await screen.findByRole('alertdialog')
      await waitFor(() => expect(within(dialog).getByRole('alert')).toHaveTextContent(/^Server unreachable$/))
      expect(screen.getByText('Delete this message forever?')).toBeInTheDocument()
      expect(screen.queryByRole('button', { name: 'Dismiss' })).not.toBeInTheDocument()
    })
  })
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

describe('reply and forward', () => {
  beforeEach(() => {
    vi.stubGlobal('fetch', vi.fn())
  })

  afterEach(() => {
    vi.unstubAllGlobals()
  })

  const date = 'Tue, 20 Oct 2026 09:30:00 +0000'

  /** Renders the message, waits for its body, and runs `action` from the header or More. */
  async function run(
    headers: MessageStructureHeaders,
    action: 'Reply' | 'Reply all' | 'Forward' | 'Forward as attachment',
    props: Partial<ComponentProps<typeof MessageView>> = {},
  ) {
    serve({ ...textMessage('Hi there.', headers), uidValidity: 7 })
    const onReply = vi.fn()
    render(
      <MessageView
        accountId="test"
        folder="INBOX"
        uid={42}
        uidValidity={7}
        ownAddresses={['alice@example.com', 'alice@example.org']}
        onReply={onReply}
        {...props}
      />,
    )
    await screen.findByText('Hi there.')
    if (action !== 'Forward as attachment') {
      fireEvent.click(screen.getByRole('button', { name: action }))
    } else {
      fireEvent.click(screen.getByRole('button', { name: 'More' }))
      fireEvent.click(await screen.findByRole('menuitem', { name: action }))
    }
    await waitFor(() => expect(onReply).toHaveBeenCalledTimes(1))
    return onReply.mock.calls[0][0] as ComposeInitialValues
  }

  it('replies to every Reply-To address, threads, quotes with the attribution line and names the origin', async () => {
    const values = await run(
      {
        from: 'Bob <bob@example.net>',
        to: 'alice@example.com',
        replyTo: 'events@example.net, Desk <desk@example.net>',
        subject: 'AW: Lunch',
        date,
        messageId: '<orig-1@example.net>',
        references: '<root-1@example.net>',
      },
      'Reply',
    )
    expect(values.to).toBe('events@example.net, Desk <desk@example.net>')
    expect(values.cc).toBeUndefined()
    expect(values.subject).toBe('AW: Lunch')
    expect(values.body).toBe(`\n\n${attributionLine(date, 'Bob <bob@example.net>', undefined, undefined)}\n> Hi there.`)
    expect(values.body).toMatch(/^\n\nOn .+, Bob wrote:\n> Hi there\.$/)
    expect(values.inReplyTo).toBe('<orig-1@example.net>')
    expect(values.references).toEqual(['<root-1@example.net>', '<orig-1@example.net>'])
    expect(values.origin).toEqual({ folder: 'INBOX', uid: 42, uidValidity: 7, action: 'reply' })
    expect(values.attachOriginal).toBeUndefined()
  })

  it('a reply to mail the user sent goes to the original To', async () => {
    const values = await run(
      { from: 'alice@example.com', to: 'Carol <carol@example.org>', subject: 'Project plan', messageId: '<s-1@example.com>' },
      'Reply',
      { folder: 'Sent' },
    )
    expect(values.to).toBe('Carol <carol@example.org>')
    expect(values.subject).toBe('Re: Project plan')
    expect(values.origin).toEqual({ folder: 'Sent', uid: 42, uidValidity: 7, action: 'reply' })
  })

  it('Reply all leaves out the addresses of every connected mailbox and duplicates', async () => {
    const values = await run(
      {
        from: 'bob@example.net',
        to: 'ALICE@example.com, carol@example.org',
        cc: 'Alice <alice@example.org>, Carol@Example.org, dave@example.net, bob@example.net',
        subject: 'Re: Lunch',
        messageId: '<orig-2@example.net>',
      },
      'Reply all',
    )
    expect(values.to).toBe('bob@example.net')
    expect(values.cc).toBe('carol@example.org, dave@example.net')
    expect(values.subject).toBe('Re: Lunch')
  })

  it("Reply all leaves out an account's address when its login is only a local part", async () => {
    const values = await run(
      {
        from: 'bob@example.net',
        to: 'Test@example.com, carol@example.org',
        subject: 'Lunch',
        messageId: '<orig-5@example.net>',
      },
      'Reply all',
      { ownAddresses: ['test@example.com'] },
    )
    expect(values.to).toBe('bob@example.net')
    expect(values.cc).toBe('carol@example.org')
  })

  it('Reply all on mail the user sent keeps the original To and Cc, without the user', async () => {
    const values = await run(
      {
        from: 'alice@example.com',
        to: 'carol@example.org',
        cc: 'dave@example.net, alice@example.com',
        subject: 'Project plan',
      },
      'Reply all',
      { folder: 'Sent' },
    )
    expect(values.to).toBe('carol@example.org')
    expect(values.cc).toBe('dave@example.net')
  })

  it('an original without a Message-ID gives no thread headers', async () => {
    const values = await run({ from: 'bob@example.net', subject: 'Lunch', references: '<r1@example.net>' }, 'Reply')
    expect(values.inReplyTo).toBeUndefined()
    expect(values.references).toBeUndefined()
  })

  it('Forward starts with the header block, threads and names the origin', async () => {
    const values = await run(
      {
        from: 'Bob <bob@example.net>',
        to: 'alice@example.com',
        cc: 'carol@example.org',
        subject: 'Re: Lunch',
        date,
        messageId: '<orig-3@example.net>',
      },
      'Forward',
    )
    expect(values.subject).toBe('Fwd: Re: Lunch')
    expect(values.body).toBe(
      '\n\n---------- Forwarded message ----------\n' +
        'From: Bob <bob@example.net>\n' +
        `Date: ${date}\n` +
        'Subject: Re: Lunch\n' +
        'To: alice@example.com\n' +
        'Cc: carol@example.org\n\nHi there.',
    )
    // Formatted compose folds the forwarded text below the same header block.
    expect(values.quote).toMatchObject({ html: '', text: 'Hi there.', header: expect.stringContaining('From: Bob <bob@example.net>') })
    expect(values.inReplyTo).toBe('<orig-3@example.net>')
    expect(values.references).toEqual(['<orig-3@example.net>'])
    expect(values.origin).toEqual({ folder: 'INBOX', uid: 42, uidValidity: 7, action: 'forward' })
    expect(values.attachOriginal).toBeUndefined()
  })

  it('Forward as attachment starts empty but the subject and names the original without fetching it', async () => {
    const values = await run(
      { from: 'bob@example.net', subject: 'WG: Lunch', messageId: '<orig-4@example.net>' },
      'Forward as attachment',
    )
    expect(values.subject).toBe('WG: Lunch')
    expect(values.body).toBe('')
    expect(values.attachments).toBeUndefined()
    expect(values.attachOriginal).toEqual({ folder: 'INBOX', uid: 42, uidValidity: 7, filename: 'WG: Lunch.eml' })
    expect(values.origin).toEqual({ folder: 'INBOX', uid: 42, uidValidity: 7, action: 'forward' })
    expect(values.inReplyTo).toBe('<orig-4@example.net>')
    expect(requested()).toEqual(['structure', 'parts/1'])
  })

  it('Forward as attachment is disabled without the folder’s UIDVALIDITY', async () => {
    serve(textMessage('Hi there.', { subject: 'Lunch' }))
    render(<MessageView accountId="test" folder="INBOX" uid={42} />)
    await screen.findByText('Hi there.')
    fireEvent.click(screen.getByRole('button', { name: 'More' }))
    expect(await screen.findByRole('menuitem', { name: 'Forward as attachment' })).toHaveAttribute('data-disabled')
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

describe('MessageView preferences', () => {
  beforeEach(() => {
    vi.stubGlobal('fetch', vi.fn())
    mockedMoveMessage.mockReset()
    mockedListTrustedSenders.mockReset().mockResolvedValue([])
  })

  afterEach(() => {
    vi.useRealTimers()
    vi.unstubAllGlobals()
    vi.restoreAllMocks()
  })

  function renderWith(preferences: Preferences, props: Partial<ComponentProps<typeof MessageView>> = {}) {
    const value = { preferences, setPreference: vi.fn(), resetLayout: vi.fn(), setFolderOrder: vi.fn(), setNotifyFolders: vi.fn() }
    return render(
      <MessageView
        accountId="test"
        folder="INBOX"
        uid={42}
        uidValidity={7}
        specialFolders={bothSpecialFolders}
        folders={allFolders}
        {...props}
      />,
      {
        wrapper: ({ children }) => (
          <PreferencesContext value={value}>
            <Providers>{children}</Providers>
          </PreferencesContext>
        ),
      },
    )
  }

  it('remote images "always" loads them for any sender, with no bar', async () => {
    serve(htmlMessage('<p>News</p><img src="https://example.com/img/logo.png" alt="Example Weekly">'))

    renderWith({ remoteImages: 'always' })

    await waitFor(async () =>
      expect((await frameDocument()).querySelector('img')?.getAttribute('src')).toBe('https://example.com/img/logo.png'),
    )
    expect(await srcDoc()).toContain('img-src data: https: http:')
    expect(screen.queryByRole('button', { name: 'Load images' })).not.toBeInTheDocument()
  })

  it('remote images "ask" keeps them hidden behind Load images', async () => {
    serve(htmlMessage('<p>News</p><img src="https://example.com/img/logo.png" alt="Example Weekly">'))

    renderWith({ remoteImages: 'ask' })

    expect(await screen.findByRole('button', { name: 'Load images' })).toBeInTheDocument()
    expect(await srcDoc()).not.toMatch(/\ssrc="https:/)
  })

  it('plain-text font monospace sets plain text in mono', async () => {
    serve(textMessage('Body.', { subject: 'Hi' }))
    renderWith({ plainTextFont: 'monospace' })
    expect(await screen.findByText('Body.')).toHaveClass('font-mono')
  })

  it('plain-text font proportional (default) does not', async () => {
    serve(textMessage('Body.', { subject: 'Hi' }))
    renderWith({})
    expect(await screen.findByText('Body.')).not.toHaveClass('font-mono')
  })

  it('confirm delete "always" asks before Delete; Delete in the dialog moves to Trash', async () => {
    serve(textMessage('Body.', { subject: 'Hi' }))
    mockedMoveMessage.mockResolvedValueOnce({ newUid: 501 })
    renderWith({ confirmDelete: 'always' })
    await screen.findByText('Body.')

    fireEvent.click(screen.getByRole('button', { name: 'Delete' }))
    const dialog = await screen.findByRole('alertdialog', { name: 'Delete message?' })
    expect(mockedMoveMessage).not.toHaveBeenCalled()

    fireEvent.click(within(dialog).getByRole('button', { name: 'Delete' }))
    await waitFor(() => expect(mockedMoveMessage).toHaveBeenCalledWith('test', 'INBOX', 42, 'Trash', 7))
  })

  it('confirm delete "always": Cancel keeps the message', async () => {
    serve(textMessage('Body.', { subject: 'Hi' }))
    renderWith({ confirmDelete: 'always' })
    await screen.findByText('Body.')

    fireEvent.click(screen.getByRole('button', { name: 'Delete' }))
    const dialog = await screen.findByRole('alertdialog', { name: 'Delete message?' })
    fireEvent.click(within(dialog).getByRole('button', { name: 'Cancel' }))

    await waitFor(() => expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument())
    expect(mockedMoveMessage).not.toHaveBeenCalled()
    expect(screen.getByText('Body.')).toBeInTheDocument()
  })

  it.each(['several', 'never'] as const)('confirm delete "%s" deletes one message at once', async (confirmDelete) => {
    serve(textMessage('Body.', { subject: 'Hi' }))
    mockedMoveMessage.mockResolvedValueOnce({ newUid: 501 })
    renderWith({ confirmDelete })
    await screen.findByText('Body.')

    fireEvent.click(screen.getByRole('button', { name: 'Delete' }))

    await waitFor(() => expect(mockedMoveMessage).toHaveBeenCalledWith('test', 'INBOX', 42, 'Trash', 7))
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
  })

  it('# through the handle asks first with confirm delete "always"', async () => {
    serve(textMessage('Body.', { subject: 'Hi' }))
    const ref = createRef<MessageViewHandle>()
    renderWith({ confirmDelete: 'always' }, { ref })
    await screen.findByText('Body.')

    act(() => ref.current?.delete())

    expect(await screen.findByRole('alertdialog', { name: 'Delete message?' })).toBeInTheDocument()
    expect(mockedMoveMessage).not.toHaveBeenCalled()
  })

  it('undo time 20 s keeps Undo for 20 s', async () => {
    serve(textMessage('Body.', { subject: 'Hi' }))
    mockedMoveMessage.mockResolvedValueOnce({ newUid: 501 })
    renderWith({ undoSeconds: 20 })
    await screen.findByText('Body.')
    vi.useFakeTimers({ shouldAdvanceTime: true })

    fireEvent.click(screen.getByRole('button', { name: 'Archive' }))
    await screen.findByRole('button', { name: 'Undo' })
    // The bottom message's timer starts in an effect.
    await act(async () => {})

    act(() => {
      vi.advanceTimersByTime(19_000)
    })
    expect(screen.getByRole('button', { name: 'Undo' })).toBeInTheDocument()
    act(() => {
      vi.advanceTimersByTime(1_500)
    })
    expect(screen.queryByRole('button', { name: 'Undo' })).not.toBeInTheDocument()
  })
})

describe('MessageView Spam / Not spam', () => {
  const spamFolders: Folder[] = [folder('INBOX'), folder('Trash'), { ...folder('Bulk'), attributes: ['\\Junk'] }]

  beforeEach(() => {
    vi.stubGlobal('fetch', vi.fn())
    serve(textMessage('Body.', { subject: 'Hi' }))
    mockedBulkMessageAction.mockReset()
    mockedMoveMessage.mockReset()
    mockedListTrustedSenders.mockReset().mockResolvedValue([])
  })

  afterEach(() => {
    vi.unstubAllGlobals()
  })

  async function open(props: Partial<ComponentProps<typeof MessageView>> = {}) {
    const ref = createRef<MessageViewHandle>()
    render(
      <MessageView
        ref={ref}
        accountId="test"
        folder="INBOX"
        uid={42}
        uidValidity={7}
        specialFolders={bothSpecialFolders}
        folders={spamFolders}
        {...props}
      />,
    )
    await screen.findByText('Body.')
    return ref
  }

  it('offers Spam outside Spam, and marks with Undo', async () => {
    mockedBulkMessageAction
      .mockResolvedValueOnce({ results: [{ folder: 'INBOX', uid: 42, error: null, newUid: 501, uidValidity: 9 }] })
      .mockResolvedValueOnce({ results: [{ folder: 'INBOX', uid: 77, error: null }] })
    mockedMoveMessage.mockResolvedValueOnce({ newUid: 77, uidValidity: 7 })
    const onMessageMoved = vi.fn()
    const onMessageRestored = vi.fn()
    await open({ onMessageMoved, onMessageRestored })

    expect(screen.queryByRole('button', { name: 'Not spam' })).not.toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Report spam' }))

    const message = await findBottomMessage('status')
    expect(message).toHaveTextContent(/^Marked as spam/)
    expect(mockedBulkMessageAction).toHaveBeenCalledWith('test', {
      action: 'spam',
      targets: [{ folder: 'INBOX', uid: 42, uidValidity: 7 }],
    })
    expect(onMessageMoved).toHaveBeenCalledWith('INBOX', 42)

    fireEvent.click(within(message).getByRole('button', { name: 'Undo' }))

    await waitFor(() => expect(mockedMoveMessage).toHaveBeenCalledWith('test', 'Bulk', 501, 'INBOX', 9))
    await waitFor(() => expect(onMessageRestored).toHaveBeenCalledWith('INBOX', 42, 77, 7))
    // Undo of Spam takes `$Junk` off again.
    expect(mockedBulkMessageAction).toHaveBeenLastCalledWith('test', {
      action: 'set_flags',
      targets: [{ folder: 'INBOX', uid: 77, uidValidity: 7 }],
      add: [],
      remove: ['$Junk'],
    })
  })

  it('offers Not spam in Spam, which moves to Inbox; its Undo leaves $NotJunk', async () => {
    mockedBulkMessageAction.mockResolvedValueOnce({
      results: [{ folder: 'Bulk', uid: 42, error: null, newUid: 501, uidValidity: 9 }],
    })
    mockedMoveMessage.mockResolvedValueOnce({ newUid: 77, uidValidity: 7 })
    const onMessageRestored = vi.fn()
    await open({ folder: 'Bulk', onMessageRestored })

    expect(screen.queryByRole('button', { name: 'Report spam' })).not.toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Not spam' }))

    const message = await findBottomMessage('status')
    expect(message).toHaveTextContent(/^Moved to Inbox/)
    expect(mockedBulkMessageAction).toHaveBeenCalledWith('test', {
      action: 'not_spam',
      targets: [{ folder: 'Bulk', uid: 42, uidValidity: 7 }],
    })

    fireEvent.click(within(message).getByRole('button', { name: 'Undo' }))

    await waitFor(() => expect(onMessageRestored).toHaveBeenCalledWith('Bulk', 42, 77, 7))
    expect(mockedMoveMessage).toHaveBeenCalledWith('test', 'INBOX', 501, 'Bulk', 9)
    expect(mockedBulkMessageAction).toHaveBeenCalledTimes(1)
  })

  it('narrow: folds into More, which runs the same action', async () => {
    // jsdom has no container queries: hiding `.hidden` is what a narrow pane does.
    const narrow = document.createElement('style')
    narrow.textContent = '.hidden { display: none; }'
    document.head.appendChild(narrow)
    try {
      mockedBulkMessageAction.mockResolvedValueOnce({
        results: [{ folder: 'INBOX', uid: 42, error: null, newUid: 501, uidValidity: 9 }],
      })
      await open()
      expect(screen.queryByRole('button', { name: 'Report spam' })).not.toBeInTheDocument()

      fireEvent.click(moreButton('bar'))
      fireEvent.click(within(await screen.findByRole('menu')).getByRole('menuitem', { name: 'Report spam' }))

      expect(await findBottomMessage('status')).toHaveTextContent(/^Marked as spam/)
    } finally {
      narrow.remove()
    }
  })

  it('! (through the handle) does the same as the button', async () => {
    mockedBulkMessageAction.mockResolvedValueOnce({
      results: [{ folder: 'INBOX', uid: 42, error: null, newUid: 501, uidValidity: 9 }],
    })
    const ref = await open()

    act(() => ref.current?.spam())

    expect(await findBottomMessage('status')).toHaveTextContent(/^Marked as spam/)
    expect(mockedBulkMessageAction).toHaveBeenCalledTimes(1)
  })

  it('without a Spam folder, Report spam is still offered: its first use makes one', async () => {
    await open({ folders: [folder('INBOX'), folder('Trash')] })

    expect(screen.getByRole('button', { name: 'Report spam' })).toBeEnabled()
    expect(screen.queryByRole('button', { name: 'Not spam' })).not.toBeInTheDocument()
  })

  describe('in Spam, on an account with no Inbox', () => {
    const noInbox: Folder[] = [folder('Trash'), { ...folder('Bulk'), attributes: ['\\Junk'] }]

    it('shows Not spam disabled, with the reason', async () => {
      await open({ folder: 'Bulk', folders: noInbox })

      const notSpam = screen.getByRole('button', { name: 'Not spam' })
      expect(notSpam).toHaveAttribute('aria-disabled', 'true')
      expect(notSpam).toHaveAttribute('aria-description', 'This account has no Inbox')
      fireEvent.click(notSpam)
      expect(mockedBulkMessageAction).not.toHaveBeenCalled()
      expect(mockedMoveMessage).not.toHaveBeenCalled()
    })

    it('! (through the handle) sends no move', async () => {
      const ref = await open({ folder: 'Bulk', folders: noInbox })

      act(() => ref.current?.spam())

      // Give a request the chance to go out before saying none did.
      await act(async () => {})
      expect(mockedBulkMessageAction).not.toHaveBeenCalled()
      expect(mockedMoveMessage).not.toHaveBeenCalled()
    })
  })

  it('goes while rows are ticked: the selection owns the actions', async () => {
    await open({ listSelecting: true })

    expect(screen.queryByRole('button', { name: 'Report spam' })).not.toBeInTheDocument()
  })

  it('a refused target reports the error and keeps the message', async () => {
    mockedBulkMessageAction.mockResolvedValueOnce({
      results: [{ folder: 'INBOX', uid: 42, error: 'Refused by the mail server' }],
    })
    const onMessageMoved = vi.fn()
    await open({ onMessageMoved })

    fireEvent.click(screen.getByRole('button', { name: 'Report spam' }))

    expect(await findBottomMessage('alert')).toHaveTextContent(/^Refused by the mail server/)
    expect(onMessageMoved).not.toHaveBeenCalled()
  })
})
