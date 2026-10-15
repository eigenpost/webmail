import { render as rtlRender, screen, waitFor, fireEvent, within, type RenderOptions } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ComponentProps, ReactElement } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { MessageView } from '@/components/message-view'
import { installMatchMedia } from '@/test-utils/match-media'
import { NotifyProvider } from '@/components/notice-host'
import type { SpecialFolders } from '@/lib/api-types'

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return {
    ...actual,
    setMessageFlags: vi.fn(),
    moveMessage: vi.fn(),
    copyMessage: vi.fn(),
    permanentlyDeleteMessage: vi.fn(),
    downloadAuthorizedFile: vi.fn(),
  }
})

import { copyMessage, downloadAuthorizedFile, moveMessage, permanentlyDeleteMessage, setMessageFlags } from '@/lib/api'
import type { Folder } from '@/lib/api-types'

function render(ui: ReactElement, options?: RenderOptions) {
  return rtlRender(ui, { wrapper: NotifyProvider, ...options })
}

/** The bottom message (spec 014): the one notice with a Dismiss button. */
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

const mockedSetMessageFlags = vi.mocked(setMessageFlags)
const mockedMoveMessage = vi.mocked(moveMessage)
const mockedCopyMessage = vi.mocked(copyMessage)
const mockedPermanentlyDeleteMessage = vi.mocked(permanentlyDeleteMessage)
const mockedDownloadAuthorizedFile = vi.mocked(downloadAuthorizedFile)

const bothSpecialFolders: SpecialFolders = { trash: 'Trash', archive: 'Archive' }

function folder(name: string): Folder {
  return { name, delimiter: '/', attributes: [], uidValidity: 1, exists: 0, unseen: 0 }
}

const allFolders: Folder[] = [folder('INBOX'), folder('Trash'), folder('Receipts')]

function textResponse(status: number, body: string, contentType = 'message/rfc822'): Response {
  return new Response(body, { status, headers: { 'Content-Type': contentType } })
}

function jsonErrorResponse(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  })
}

describe('MessageView', () => {
  beforeEach(() => {
    vi.stubGlobal('fetch', vi.fn())
    mockedSetMessageFlags.mockReset()
    mockedMoveMessage.mockReset()
    mockedCopyMessage.mockReset()
    mockedPermanentlyDeleteMessage.mockReset()
    mockedDownloadAuthorizedFile.mockReset()
  })

  afterEach(() => {
    vi.unstubAllGlobals()
  })

  it('renders a placeholder when uid is null', () => {
    render(<MessageView accountId="test" folder="INBOX" uid={null} />)

    expect(screen.getByText(/select a message to view/i)).toBeInTheDocument()
    expect(fetch).not.toHaveBeenCalled()
  })

  it('renders a placeholder when folder is null', () => {
    render(<MessageView accountId="test" folder={null} uid={42} />)

    expect(screen.getByText(/select a message to view/i)).toBeInTheDocument()
  })

  it('streams, parses, and renders the decoded plain-text body (not the raw headers)', async () => {
    vi.mocked(fetch).mockResolvedValueOnce(
      textResponse(200, 'From: a@example.com\nSubject: Hi\n\nHello world.'),
    )

    render(<MessageView accountId="test" folder="INBOX" uid={42} />)

    expect(fetch).toHaveBeenCalledWith(
      `${import.meta.env.VITE_API_BASE_URL}/api/v1/accounts/test/folders/INBOX/messages/42/parts/-`,
      expect.objectContaining({ signal: expect.anything() }),
    )

    await waitFor(() => expect(screen.getByText('Hello world.')).toBeInTheDocument())
    // The raw header block is not shown as if it were message content.
    expect(screen.queryByText(/from: a@example\.com/i)).not.toBeInTheDocument()
  })

  it('prefers the envelope prop for the header block over the raw header block', async () => {
    vi.mocked(fetch).mockResolvedValueOnce(
      textResponse(200, 'From: raw@example.com\nSubject: Raw Subject\n\nBody text.'),
    )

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
    expect(screen.getByText(/envelope@example\.com/)).toBeInTheDocument()
    expect(screen.queryByText('Raw Subject')).not.toBeInTheDocument()
  })

  it('decodes RFC 2047 encoded-word subjects when falling back to the raw header', async () => {
    const encodedSubject = `=?UTF-8?B?${Buffer.from('Café Meeting').toString('base64')}?=`
    vi.mocked(fetch).mockResolvedValueOnce(textResponse(200, `Subject: ${encodedSubject}\n\nBody.`))

    render(<MessageView accountId="test" folder="INBOX" uid={42} />)

    await waitFor(() => expect(screen.getByText('Café Meeting')).toBeInTheDocument())
  })

  it('renders an HTML body inside a sandboxed iframe, not injected into the page DOM', async () => {
    vi.mocked(fetch).mockResolvedValueOnce(
      textResponse(
        200,
        'Content-Type: text/html; charset=utf-8\n\n<p>Hello <b>HTML</b> world.</p>',
      ),
    )

    render(<MessageView accountId="test" folder="INBOX" uid={42} />)

    const iframe = await screen.findByTitle('Message content')
    expect(iframe.tagName).toBe('IFRAME')
    expect(iframe.getAttribute('sandbox')).toBe('allow-popups allow-popups-to-escape-sandbox')
    expect(iframe).toHaveAttribute('srcdoc', expect.stringContaining('Hello'))
    // The HTML lives only as the iframe's own srcdoc string, isolated in its own
    // document — never as live elements in the outer page's DOM.
    expect(document.querySelector('b')).not.toBeInTheDocument()
  })

  it('preserves inline styles and <style> blocks in an HTML body (the sandboxed iframe isolates them)', async () => {
    vi.mocked(fetch).mockResolvedValueOnce(
      textResponse(
        200,
        'Content-Type: text/html; charset=utf-8\n\n' +
          '<style>.big { font-size: 2em; }</style>' +
          '<p style="color: red;">Styled paragraph.</p>',
      ),
    )

    render(<MessageView accountId="test" folder="INBOX" uid={42} />)

    const iframe = await screen.findByTitle('Message content')
    const srcDoc = iframe.getAttribute('srcdoc') ?? ''
    expect(srcDoc).toContain('style="color: red;"')
    expect(srcDoc).toContain('<style>.big { font-size: 2em; }</style>')
  })

  it('strips script tags from an HTML body before handing it to the iframe', async () => {
    vi.mocked(fetch).mockResolvedValueOnce(
      textResponse(
        200,
        'Content-Type: text/html; charset=utf-8\n\n<p>Hi</p><script>alert(1)</script>',
      ),
    )

    render(<MessageView accountId="test" folder="INBOX" uid={42} />)

    const iframe = await screen.findByTitle('Message content')
    expect(iframe.getAttribute('srcdoc')).not.toContain('<script>')
  })

  it('lists attachments, downloading via downloadAuthorizedFile (not a bare href) built from the part path', async () => {
    const boundary = 'BOUNDARY'
    const pdfBase64 = btoa('not a real pdf')
    const raw = [
      `Content-Type: multipart/mixed; boundary="${boundary}"`,
      '',
      `--${boundary}`,
      'Content-Type: text/plain; charset=utf-8',
      '',
      'See attached.',
      `--${boundary}`,
      'Content-Type: application/pdf; name="report.pdf"',
      'Content-Disposition: attachment; filename="report.pdf"',
      'Content-Transfer-Encoding: base64',
      '',
      pdfBase64,
      `--${boundary}--`,
      '',
    ].join('\n')
    vi.mocked(fetch).mockResolvedValueOnce(textResponse(200, raw))
    mockedDownloadAuthorizedFile.mockResolvedValueOnce(undefined)

    render(<MessageView accountId="test" folder="INBOX" uid={42} />)

    await waitFor(() => expect(screen.getByText('See attached.')).toBeInTheDocument())
    fireEvent.click(screen.getByRole('button', { name: /report\.pdf/ }))

    expect(mockedDownloadAuthorizedFile).toHaveBeenCalledWith(
      `${import.meta.env.VITE_API_BASE_URL}/api/v1/accounts/test/folders/INBOX/messages/42/parts/2`,
      'report.pdf',
    )
  })

  it('lists an unnamed non-text part as a downloadable attachment rather than dropping it', async () => {
    vi.mocked(fetch).mockResolvedValueOnce(
      textResponse(200, 'Content-Type: application/octet-stream\n\nirrelevant'),
    )

    render(<MessageView accountId="test" folder="INBOX" uid={42} />)

    await waitFor(() =>
      expect(screen.getByText(/Attachment \(application\/octet-stream\)/)).toBeInTheDocument(),
    )
    expect(screen.queryByText('No content')).not.toBeInTheDocument()
  })

  it('shows an empty-body message when a multipart message resolves to zero usable parts', async () => {
    vi.mocked(fetch).mockResolvedValueOnce(
      textResponse(200, 'Content-Type: multipart/mixed; boundary="B1"\r\n\r\n--B1--\r\n'),
    )

    render(<MessageView accountId="test" folder="INBOX" uid={42} />)

    await waitFor(() => expect(screen.getByText('No content')).toBeInTheDocument())
  })

  it('toggles a raw-source view of the untouched wire bytes from the overflow menu', async () => {
    const raw = 'Subject: Hi\n\nHello world.'
    vi.mocked(fetch).mockResolvedValueOnce(textResponse(200, raw))

    render(<MessageView accountId="test" folder="INBOX" uid={42} />)

    await waitFor(() => expect(screen.getByText('Hello world.')).toBeInTheDocument())
    expect(screen.queryByText(/Subject: Hi/)).not.toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: 'More' }))
    fireEvent.click(await screen.findByRole('menuitem', { name: /view raw source/i }))

    await waitFor(() => expect(screen.getByText(/Subject: Hi/)).toBeInTheDocument())
  })

  it('percent-encodes the folder name in the request URL', async () => {
    vi.mocked(fetch).mockResolvedValueOnce(textResponse(200, 'body'))

    render(<MessageView accountId="test" folder="Sub Folder" uid={7} />)

    await waitFor(() =>
      expect(fetch).toHaveBeenCalledWith(
        expect.stringContaining('Sub%20Folder'),
        expect.anything(),
      ),
    )
  })

  it('renders a distinct message for imap_unavailable', async () => {
    vi.mocked(fetch).mockResolvedValueOnce(
      jsonErrorResponse(502, { error: 'imap_unavailable', message: 'down' }),
    )

    render(<MessageView accountId="test" folder="INBOX" uid={1} />)

    await waitFor(() => expect(screen.getByRole('alert')).toBeInTheDocument())
    expect(screen.getByText(/^Server unreachable$/)).toBeInTheDocument()
  })

  it('renders a distinct message for not_found', async () => {
    vi.mocked(fetch).mockResolvedValueOnce(
      jsonErrorResponse(404, { error: 'not_found', message: 'nope' }),
    )

    render(<MessageView accountId="test" folder="INBOX" uid={1} />)

    await waitFor(() => expect(screen.getByText(/message not found/i)).toBeInTheDocument())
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

  it('does not show a late body for the same UID in the previous folder (012 R5)', async () => {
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
    resolveOld(textResponse(200, 'Subject: Old\n\nOld body.'))
    await new Promise((resolve) => setTimeout(resolve, 0))

    expect(screen.queryByText('Old body.')).not.toBeInTheDocument()
    expect(onLoaded).not.toHaveBeenCalled()
  })

  it('reports a found body with onLoaded and a 404 with onNotFound', async () => {
    vi.mocked(fetch)
      .mockResolvedValueOnce(textResponse(200, 'Subject: Hi\n\nHello.'))
      .mockResolvedValueOnce(jsonErrorResponse(404, { error: 'not_found', message: 'nope' }))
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
    it('renders Reply, Archive, Delete, and Mark unread in that order when both special folders resolve', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(textResponse(200, 'Subject: Hi\n\nBody.'))

      render(<MessageView accountId="test" folder="INBOX" uid={1} specialFolders={bothSpecialFolders} />)

      await waitFor(() => expect(screen.getByText('Body.')).toBeInTheDocument())

      // Icon-only buttons: accessible name comes from aria-label, not visible text.
      const buttons = screen
        .getAllByRole('button')
        .filter((b) => ['Reply', 'Archive', 'Delete', 'Mark unread'].includes(b.getAttribute('aria-label') ?? ''))
      expect(buttons.map((b) => b.getAttribute('aria-label'))).toEqual(['Reply', 'Archive', 'Delete', 'Mark unread'])
    })

    it('hides Mark unread in Drafts', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(textResponse(200, 'Subject: Hi\n\nBody.'))

      render(
        <MessageView
          accountId="test"
          folder="Work in progress"
          uid={1}
          specialFolders={bothSpecialFolders}
          folders={[
            { name: 'Work in progress', delimiter: '/', attributes: ['\\Drafts'], uidValidity: 1, exists: 1, unseen: 0 },
          ]}
        />,
      )

      await waitFor(() => expect(screen.getByText('Body.')).toBeInTheDocument())
      expect(screen.getByRole('button', { name: 'Reply' })).toBeInTheDocument()
      expect(screen.queryByRole('button', { name: 'Mark unread' })).not.toBeInTheDocument()
    })

    it('hides Archive when specialFolders.archive is null', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(textResponse(200, 'Subject: Hi\n\nBody.'))

      render(
        <MessageView
          accountId="test"
          folder="INBOX"
          uid={1}
          specialFolders={{ trash: 'Trash', archive: null }}
        />,
      )

      await waitFor(() => expect(screen.getByText('Body.')).toBeInTheDocument())
      expect(screen.queryByRole('button', { name: 'Archive' })).not.toBeInTheDocument()
      expect(screen.getByRole('button', { name: 'Delete' })).toBeInTheDocument()
    })

    it('hides Delete when specialFolders.trash is null', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(textResponse(200, 'Subject: Hi\n\nBody.'))

      render(
        <MessageView
          accountId="test"
          folder="INBOX"
          uid={1}
          specialFolders={{ trash: null, archive: 'Archive' }}
        />,
      )

      await waitFor(() => expect(screen.getByText('Body.')).toBeInTheDocument())
      expect(screen.queryByRole('button', { name: 'Delete' })).not.toBeInTheDocument()
    })

    it('hides both Archive and Delete when specialFolders is not provided', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(textResponse(200, 'Subject: Hi\n\nBody.'))

      render(<MessageView accountId="test" folder="INBOX" uid={1} />)

      await waitFor(() => expect(screen.getByText('Body.')).toBeInTheDocument())
      expect(screen.queryByRole('button', { name: 'Archive' })).not.toBeInTheDocument()
      expect(screen.queryByRole('button', { name: 'Delete' })).not.toBeInTheDocument()
    })

    it('shows Unarchive instead of Archive when viewing the Archive folder itself, moving the message to INBOX', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(textResponse(200, 'Subject: Hi\n\nBody.'))
      mockedMoveMessage.mockResolvedValueOnce({ newUid: 501 })

      render(
        <MessageView accountId="test" folder="Archive" uid={42} uidValidity={7} specialFolders={bothSpecialFolders} />,
      )

      await waitFor(() => expect(screen.getByText('Body.')).toBeInTheDocument())
      expect(screen.queryByRole('button', { name: 'Archive' })).not.toBeInTheDocument()
      fireEvent.click(screen.getByRole('button', { name: 'Unarchive' }))

      await waitFor(() => expect(mockedMoveMessage).toHaveBeenCalledWith('test', 'Archive', 42, 'INBOX', 7))
    })

    it('archives the open message via move, calls onMessageMoved, and notifies onFoldersChanged', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(textResponse(200, 'Subject: Hi\n\nBody.'))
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
      vi.mocked(fetch).mockResolvedValueOnce(textResponse(200, 'Subject: Hi\n\nBody.'))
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
      vi.mocked(fetch).mockResolvedValueOnce(textResponse(200, 'Subject: Hi\n\nBody.'))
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
      vi.mocked(fetch).mockResolvedValueOnce(textResponse(200, 'Subject: Hi\n\nBody.'))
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
      fireEvent.click(screen.getByRole('button', { name: 'Mark unread' }))

      await waitFor(() =>
        expect(mockedSetMessageFlags).toHaveBeenCalledWith('test', 'INBOX', 42, [], ['\\Seen'], 7),
      )
      await waitFor(() => expect(onFoldersChanged).toHaveBeenCalled())
    })

    it('a 409 uid_validity_changed shows the error and reports it once', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(textResponse(200, 'Subject: Hi\n\nBody.'))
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
      vi.mocked(fetch).mockResolvedValueOnce(textResponse(200, 'Subject: Hi\n\nBody.'))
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
      vi.mocked(fetch).mockResolvedValueOnce(textResponse(200, 'Subject: Hi\n\nBody.'))
      const { ApiError } = await import('@/lib/api')
      mockedSetMessageFlags.mockRejectedValueOnce(
        new ApiError({ status: 409, code: 'reauth_required', message: 'x' }),
      )

      render(<MessageView accountId="test" folder="INBOX" uid={42} specialFolders={bothSpecialFolders} />)

      await waitFor(() => expect(screen.getByText('Body.')).toBeInTheDocument())
      fireEvent.click(screen.getByRole('button', { name: 'Mark unread' }))

      await waitFor(() => expect(screen.getByText(/sign in again/i)).toBeInTheDocument())
    })
  })

  describe('bottom message (014)', () => {
    async function openArchived(props: Partial<ComponentProps<typeof MessageView>> = {}) {
      vi.mocked(fetch).mockResolvedValueOnce(textResponse(200, 'Subject: Hi\n\nBody.'))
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
      vi.mocked(fetch).mockResolvedValueOnce(textResponse(200, 'Subject: Hi\n\nBody.'))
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

      fireEvent.click(screen.getByRole('button', { name: 'Mark unread' }))
      await waitFor(() =>
        expect(bottomMessage('alert')).toHaveTextContent(/^Something went wrong performing that action$/),
      )
      expect(screen.getAllByRole('alert')).toHaveLength(1)
    })

    it('a failed attachment download is a danger bottom message naming it', async () => {
      const boundary = 'B'
      const raw = [
        `Content-Type: multipart/mixed; boundary="${boundary}"`,
        '',
        `--${boundary}`,
        'Content-Type: text/plain',
        '',
        'Body.',
        `--${boundary}`,
        'Content-Type: application/pdf; name="report.pdf"',
        'Content-Disposition: attachment; filename="report.pdf"',
        '',
        'x',
        `--${boundary}--`,
        '',
      ].join('\n')
      vi.mocked(fetch).mockResolvedValueOnce(textResponse(200, raw))
      mockedDownloadAuthorizedFile.mockRejectedValueOnce(new Error('network error'))
      render(<MessageView accountId="test" folder="INBOX" uid={42} />)

      fireEvent.click(await screen.findByRole('button', { name: /report\.pdf/ }))
      expect(await findBottomMessage('alert')).toHaveTextContent(/^Couldn't download "report\.pdf"/)
    })

    it('a failed print is a danger bottom message', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(textResponse(200, 'Subject: Hello\n\nBody.'))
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
      vi.mocked(fetch).mockResolvedValueOnce(
        textResponse(200, 'From: sender@example.com\nSubject: Hello\n\nOriginal line one.\nOriginal line two.'),
      )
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

      expect(onReply).toHaveBeenCalledTimes(1)
      const initialValues = onReply.mock.calls[0][0]
      expect(initialValues.to).toBe('sender@example.com')
      expect(initialValues.subject).toBe('Re: Hello')
      expect(initialValues.body).toContain('sender@example.com wrote:')
      expect(initialValues.body).toContain('> Original line one.')
      expect(initialValues.body).toContain('> Original line two.')
    })

    it('does not double-prefix an already-"Re:" subject', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(textResponse(200, 'Subject: Re: Hello\n\nBody.'))
      const onReply = vi.fn()

      render(<MessageView accountId="test" folder="INBOX" uid={1} onReply={onReply} />)

      await waitFor(() => expect(screen.getByText('Body.')).toBeInTheDocument())
      fireEvent.click(screen.getByRole('button', { name: 'Reply' }))

      expect(onReply.mock.calls[0][0].subject).toBe('Re: Hello')
    })
  })

  describe('reply-all pre-fill', () => {
    it('composes Cc from To+Cc, excluding the account’s own address when imapUsername matches', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(textResponse(200, 'Subject: Hello\n\nBody.'))
      const onReply = vi.fn()

      render(
        <MessageView
          accountId="test"
          folder="INBOX"
          uid={1}
          imapUsername="me@example.com"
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
      fireEvent.click(screen.getByRole('button', { name: 'Reply All' }))

      expect(onReply).toHaveBeenCalledTimes(1)
      const initialValues = onReply.mock.calls[0][0]
      expect(initialValues.to).toBe('sender@example.com')
      expect(initialValues.cc).toBe('Bob <bob@example.com>, carol@example.com')
      expect(initialValues.subject).toBe('Re: Hello')
    })

    it('includes every original recipient when imapUsername matches none of them', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(textResponse(200, 'Subject: Hello\n\nBody.'))
      const onReply = vi.fn()

      render(
        <MessageView
          accountId="test"
          folder="INBOX"
          uid={1}
          imapUsername="someone-else"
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
      fireEvent.click(screen.getByRole('button', { name: 'Reply All' }))

      expect(onReply.mock.calls[0][0].cc).toBe('me@example.com')
    })

    it('behaves like Reply (no Cc) when the message has no other recipients', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(textResponse(200, 'Subject: Hello\n\nBody.'))
      const onReply = vi.fn()

      render(
        <MessageView
          accountId="test"
          folder="INBOX"
          uid={1}
          imapUsername="me@example.com"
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
      fireEvent.click(screen.getByRole('button', { name: 'Reply All' }))

      expect(onReply.mock.calls[0][0].cc).toBeUndefined()
    })
  })

  describe('forward pre-fill', () => {
    const boundary = 'BOUNDARY'
    const pdfBase64 = btoa('not a real pdf')
    const rawWithAttachment = [
      'Subject: Hello',
      `Content-Type: multipart/mixed; boundary="${boundary}"`,
      '',
      `--${boundary}`,
      'Content-Type: text/plain; charset=utf-8',
      '',
      'Original body.',
      `--${boundary}`,
      'Content-Type: application/pdf; name="report.pdf"',
      'Content-Disposition: attachment; filename="report.pdf"',
      'Content-Transfer-Encoding: base64',
      '',
      pdfBase64,
      `--${boundary}--`,
      '',
    ].join('\n')

    it('prefixes "Fwd:", quotes the original message, and carries the attachment as a File', async () => {
      vi.mocked(fetch)
        .mockResolvedValueOnce(textResponse(200, rawWithAttachment))
        .mockResolvedValueOnce(new Response('not a real pdf', { status: 200 }))
      const onReply = vi.fn()

      render(<MessageView accountId="test" folder="INBOX" uid={1} onReply={onReply} />)

      await waitFor(() => expect(screen.getByText('Original body.')).toBeInTheDocument())
      fireEvent.click(screen.getByRole('button', { name: 'More' }))
      fireEvent.click(await screen.findByRole('menuitem', { name: /forward/i }))

      await waitFor(() => expect(onReply).toHaveBeenCalledTimes(1))
      const initialValues = onReply.mock.calls[0][0]
      expect(initialValues.subject).toBe('Fwd: Hello')
      expect(initialValues.body).toContain('Forwarded message')
      expect(initialValues.body).toContain('Original body.')
      expect(initialValues.attachments).toHaveLength(1)
      expect(initialValues.attachments[0].name).toBe('report.pdf')
    })

    it('warns in the bottom message but still forwards when an attachment fails to fetch', async () => {
      vi.mocked(fetch)
        .mockResolvedValueOnce(textResponse(200, rawWithAttachment))
        .mockRejectedValueOnce(new Error('network error'))
      const onReply = vi.fn()

      render(<MessageView accountId="test" folder="INBOX" uid={1} onReply={onReply} />)

      await waitFor(() => expect(screen.getByText('Original body.')).toBeInTheDocument())
      fireEvent.click(screen.getByRole('button', { name: 'More' }))
      fireEvent.click(await screen.findByRole('menuitem', { name: /forward/i }))

      await waitFor(() => expect(onReply).toHaveBeenCalledTimes(1))
      expect(onReply.mock.calls[0][0].attachments).toHaveLength(0)
      const message = await findBottomMessage('alert')
      expect(message).toHaveAttribute('data-tone', 'warning')
      expect(message).toHaveTextContent(/^Couldn't include "report\.pdf"/)
    })

    it('several failed attachments give one warning for the forward', async () => {
      const raw = rawWithAttachment.replace(
        `--${boundary}--`,
        [
          `--${boundary}`,
          'Content-Type: image/png; name="photo.png"',
          'Content-Disposition: attachment; filename="photo.png"',
          '',
          'x',
          `--${boundary}--`,
        ].join('\n'),
      )
      vi.mocked(fetch)
        .mockResolvedValueOnce(textResponse(200, raw))
        .mockRejectedValueOnce(new Error('network error'))
        .mockResolvedValueOnce(new Response('', { status: 500 }))
      const onReply = vi.fn()

      render(<MessageView accountId="test" folder="INBOX" uid={1} onReply={onReply} />)

      await waitFor(() => expect(screen.getByText('Original body.')).toBeInTheDocument())
      fireEvent.click(screen.getByRole('button', { name: 'More' }))
      fireEvent.click(await screen.findByRole('menuitem', { name: /forward/i }))

      await waitFor(() => expect(onReply).toHaveBeenCalledTimes(1))
      const message = await findBottomMessage('alert')
      expect(message).toHaveAttribute('data-tone', 'warning')
      expect(message).toHaveTextContent(/^Couldn't include 2 attachments/)
    })

    it('Forward is disabled until the message finishes loading', async () => {
      vi.mocked(fetch).mockImplementation(() => new Promise(() => {})) // never resolves
      render(<MessageView accountId="test" folder="INBOX" uid={1} />)

      fireEvent.click(screen.getByRole('button', { name: 'More' }))
      expect(await screen.findByRole('menuitem', { name: /forward/i })).toHaveAttribute('data-disabled')
    })
  })

  describe('download', () => {
    it('downloads the whole-message endpoint via downloadAuthorizedFile (not a bare href)', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(textResponse(200, 'Subject: Hello\n\nBody.'))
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
      vi.mocked(fetch).mockResolvedValueOnce(textResponse(200, 'Subject: Hello\n\nBody.'))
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
      vi.mocked(fetch).mockResolvedValueOnce(textResponse(200, 'Subject: Hello\n\nBody.'))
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
    it('always shows "Copy to folder" in the overflow menu, regardless of the open folder', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(textResponse(200, 'Subject: Hi\n\nBody.'))

      render(<MessageView accountId="test" folder="INBOX" uid={1} specialFolders={bothSpecialFolders} />)

      await waitFor(() => expect(screen.getByText('Body.')).toBeInTheDocument())
      fireEvent.click(screen.getByRole('button', { name: 'More' }))
      expect(await screen.findByRole('menuitem', { name: /copy to folder/i })).toBeInTheDocument()
    })

    it('opens the copy-to-folder dialog and copies the message on confirm', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(textResponse(200, 'Subject: Hi\n\nBody.'))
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

      const user = userEvent.setup()
      await waitFor(() => expect(screen.getByText('Body.')).toBeInTheDocument())
      fireEvent.click(screen.getByRole('button', { name: 'More' }))
      fireEvent.click(await screen.findByRole('menuitem', { name: /copy to folder/i }))

      expect(await screen.findByText('Copy to folder')).toBeInTheDocument()
      // A realistic pointerdown/pointerup/click sequence (`userEvent`, not a raw
      // `fireEvent.click`) — `@base-ui/react`'s Select popup only commits a selection
      // from that fuller interaction sequence (see copy-to-folder-dialog.test.tsx).
      await user.click(screen.getByRole('combobox', { name: /destination folder/i }))
      await user.click(await screen.findByRole('option', { name: 'Receipts' }))
      fireEvent.click(screen.getByRole('button', { name: 'Copy' }))

      await waitFor(() => expect(mockedCopyMessage).toHaveBeenCalledWith('test', 'INBOX', 42, 'Receipts', 7))
    })

    it('hides "Permanently delete" when the open folder is not Trash', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(textResponse(200, 'Subject: Hi\n\nBody.'))

      render(<MessageView accountId="test" folder="INBOX" uid={1} specialFolders={bothSpecialFolders} />)

      await waitFor(() => expect(screen.getByText('Body.')).toBeInTheDocument())
      fireEvent.click(screen.getByRole('button', { name: 'More' }))
      await screen.findByRole('menuitem', { name: /copy to folder/i })
      expect(screen.queryByRole('menuitem', { name: /permanently delete/i })).not.toBeInTheDocument()
    })

    it('shows "Permanently delete" behind a confirmation when viewing Trash, and does nothing on cancel', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(textResponse(200, 'Subject: Hi\n\nBody.'))

      render(<MessageView accountId="test" folder="Trash" uid={1} specialFolders={bothSpecialFolders} />)

      await waitFor(() => expect(screen.getByText('Body.')).toBeInTheDocument())
      fireEvent.click(screen.getByRole('button', { name: 'More' }))
      fireEvent.click(await screen.findByRole('menuitem', { name: /permanently delete/i }))

      expect(await screen.findByText('Permanently delete this message?')).toBeInTheDocument()
      fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))

      await waitFor(() =>
        expect(screen.queryByText('Permanently delete this message?')).not.toBeInTheDocument(),
      )
      expect(mockedPermanentlyDeleteMessage).not.toHaveBeenCalled()
    })

    it('permanently deletes the open message on confirm and notifies onMessageMoved/onFoldersChanged', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(textResponse(200, 'Subject: Hi\n\nBody.'))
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
      fireEvent.click(screen.getByRole('button', { name: 'More' }))
      fireEvent.click(await screen.findByRole('menuitem', { name: /permanently delete/i }))
      fireEvent.click(await screen.findByRole('button', { name: 'Permanently delete' }))

      await waitFor(() => expect(mockedPermanentlyDeleteMessage).toHaveBeenCalledWith('test', 42, 3))
      await waitFor(() => expect(onMessageMoved).toHaveBeenCalledWith('Trash', 42))
      await waitFor(() => expect(onFoldersChanged).toHaveBeenCalled())
    })

    it('surfaces a permanent-delete failure inline and keeps the confirmation open', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(textResponse(200, 'Subject: Hi\n\nBody.'))
      const { ApiError } = await import('@/lib/api')
      mockedPermanentlyDeleteMessage.mockRejectedValueOnce(
        new ApiError({ status: 502, code: 'imap_unavailable', message: 'down' }),
      )

      render(<MessageView accountId="test" folder="Trash" uid={42} specialFolders={bothSpecialFolders} />)

      await waitFor(() => expect(screen.getByText('Body.')).toBeInTheDocument())
      fireEvent.click(screen.getByRole('button', { name: 'More' }))
      fireEvent.click(await screen.findByRole('menuitem', { name: /permanently delete/i }))
      fireEvent.click(await screen.findByRole('button', { name: 'Permanently delete' }))

      const dialog = await screen.findByRole('alertdialog')
      await waitFor(() => expect(within(dialog).getByRole('alert')).toHaveTextContent(/^Server unreachable$/))
      expect(screen.getByText('Permanently delete this message?')).toBeInTheDocument()
      expect(screen.queryByRole('button', { name: 'Dismiss' })).not.toBeInTheDocument()
    })
  })
})

describe('MessageView toolbar by pane width (015)', () => {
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
    vi.mocked(fetch).mockImplementation(async () => textResponse(200, 'Subject: Hello\n\nBody.'))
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
        imapUsername="me@example.com"
        specialFolders={bothSpecialFolders}
        folders={allFolders}
        onReply={onReply}
        {...props}
      />,
    )
    await waitFor(() => expect(screen.getByText('Body.')).toBeInTheDocument())
    return { onReply, ...view }
  }

  async function openMore() {
    fireEvent.click(screen.getByRole('button', { name: 'More' }))
    return screen.findByRole('menu')
  }

  it('keeps Reply, Archive, Delete and More as buttons at any pane width', async () => {
    const primary = ['Reply', 'Archive', 'Delete', 'More']
    const wide = await renderView()
    for (const name of primary) expect(screen.getByRole('button', { name })).toBeInTheDocument()
    wide.unmount()

    makeNarrow()
    await renderView()
    for (const name of primary) expect(screen.getByRole('button', { name })).toBeInTheDocument()
  })

  it('wide: Reply All and Mark unread are buttons, not More items', async () => {
    await renderView()

    expect(screen.getByRole('button', { name: 'Reply All' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Mark unread' })).toBeInTheDocument()
    const menu = await openMore()
    expect(within(menu).queryByRole('menuitem', { name: 'Reply All' })).not.toBeInTheDocument()
    expect(within(menu).queryByRole('menuitem', { name: 'Mark unread' })).not.toBeInTheDocument()
  })

  it('narrow: Reply All in More replies exactly as the button does', async () => {
    const wide = await renderView()
    fireEvent.click(screen.getByRole('button', { name: 'Reply All' }))
    const fromButton = wide.onReply.mock.calls[0][0]
    wide.unmount()

    makeNarrow()
    const narrow = await renderView()
    expect(screen.queryByRole('button', { name: 'Reply All' })).not.toBeInTheDocument()
    const menu = await openMore()
    fireEvent.click(within(menu).getByRole('menuitem', { name: 'Reply All' }))

    expect(narrow.onReply).toHaveBeenCalledWith(fromButton)
    expect(fromButton.cc).toBe('Bob <bob@example.com>')
  })

  it('narrow: Mark unread in More sends the same flags as the button', async () => {
    mockedSetMessageFlags.mockResolvedValue(undefined)
    const wide = await renderView()
    fireEvent.click(screen.getByRole('button', { name: 'Mark unread' }))
    await waitFor(() => expect(mockedSetMessageFlags).toHaveBeenCalledTimes(1))
    const fromButton = mockedSetMessageFlags.mock.calls[0]
    wide.unmount()

    makeNarrow()
    await renderView()
    expect(screen.queryByRole('button', { name: 'Mark unread' })).not.toBeInTheDocument()
    const menu = await openMore()
    fireEvent.click(within(menu).getByRole('menuitem', { name: 'Mark unread' }))

    await waitFor(() => expect(mockedSetMessageFlags).toHaveBeenCalledTimes(2))
    expect(mockedSetMessageFlags.mock.calls[1]).toEqual(fromButton)
    expect(fromButton).toEqual(['test', 'INBOX', 42, [], ['\\Seen'], 7])
  })

  it('moves the open message from More, offering neither its own folder nor Drafts', async () => {
    mockedMoveMessage.mockResolvedValueOnce({ newUid: 3, uidValidity: 9 })
    const onMessageMoved = vi.fn()
    await renderView({
      folders: [...allFolders, { ...folder('Drafts'), attributes: ['\\Drafts'] }],
      onMessageMoved,
    })

    const menu = await openMore()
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
    const wideMenu = await openMore()
    expect(within(wideMenu).queryByRole('menuitem', { name: 'Previous message' })).not.toBeInTheDocument()
    expect(within(wideMenu).queryByRole('menuitem', { name: 'Next message' })).not.toBeInTheDocument()
    wide.unmount()

    // What the coarse-pointer container query does to the Previous/Next group.
    narrowStyle = document.createElement('style')
    narrowStyle.textContent = '.pointer-coarse\\:\\@max-\\[28rem\\]\\:hidden { display: none; }'
    document.head.appendChild(narrowStyle)
    await renderView({ onPrevious, onNext, hasPrevious: true, hasNext: false })
    fireEvent.click(within(await openMore()).getByRole('menuitem', { name: 'Previous message' }))
    expect(onPrevious).toHaveBeenCalledOnce()

    expect(within(await openMore()).getByRole('menuitem', { name: 'Next message' })).toHaveAttribute('data-disabled')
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
