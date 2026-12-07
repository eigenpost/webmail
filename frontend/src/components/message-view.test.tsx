/** MessageView: opening a message, its body, images, remote content, trusted senders and attachments. */
import { screen, waitFor, fireEvent } from '@testing-library/react'
import { act, type ReactElement } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { MessageView } from '@/components/message-view'
import { AppConnectionContext, type AppConnectionValue } from '@/context/connection-context'
import { installMatchMedia } from '@/test-utils/match-media'
import {
  answer,
  attachment,
  BASE,
  bothSpecialFolders,
  findBottomMessage,
  frameDocument,
  htmlMessage,
  htmlPart,
  inlineImage,
  jsonErrorResponse,
  render,
  requested,
  serve,
  srcDoc,
  stubObjectUrls,
  stubWindowOpen,
  textMessage,
  textPart,
  windows1252,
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

import {
  copyMessage,
  downloadAuthorizedFile,
  listTrustedSenders,
  moveMessage,
  permanentlyDeleteMessage,
  setMessageFlags,
  trustSender,
} from '@/lib/api'

const mockedSetMessageFlags = vi.mocked(setMessageFlags)
const mockedMoveMessage = vi.mocked(moveMessage)
const mockedCopyMessage = vi.mocked(copyMessage)
const mockedPermanentlyDeleteMessage = vi.mocked(permanentlyDeleteMessage)
const mockedDownloadAuthorizedFile = vi.mocked(downloadAuthorizedFile)
const mockedListTrustedSenders = vi.mocked(listTrustedSenders)
const mockedTrustSender = vi.mocked(trustSender)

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
})
