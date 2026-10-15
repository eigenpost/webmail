import { render, screen, waitFor, fireEvent } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { MessageView } from '@/components/message-view'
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

    fireEvent.click(screen.getByRole('button', { name: 'More actions' }))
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
      fireEvent.click(screen.getByRole('button', { name: 'More actions' }))
      fireEvent.click(await screen.findByRole('menuitem', { name: /forward/i }))

      await waitFor(() => expect(onReply).toHaveBeenCalledTimes(1))
      const initialValues = onReply.mock.calls[0][0]
      expect(initialValues.subject).toBe('Fwd: Hello')
      expect(initialValues.body).toContain('Forwarded message')
      expect(initialValues.body).toContain('Original body.')
      expect(initialValues.attachments).toHaveLength(1)
      expect(initialValues.attachments[0].name).toBe('report.pdf')
    })

    it("surfaces a notice but still forwards the rest when an attachment fails to fetch", async () => {
      vi.mocked(fetch)
        .mockResolvedValueOnce(textResponse(200, rawWithAttachment))
        .mockRejectedValueOnce(new Error('network error'))
      const onReply = vi.fn()

      render(<MessageView accountId="test" folder="INBOX" uid={1} onReply={onReply} />)

      await waitFor(() => expect(screen.getByText('Original body.')).toBeInTheDocument())
      fireEvent.click(screen.getByRole('button', { name: 'More actions' }))
      fireEvent.click(await screen.findByRole('menuitem', { name: /forward/i }))

      await waitFor(() => expect(onReply).toHaveBeenCalledTimes(1))
      expect(onReply.mock.calls[0][0].attachments).toHaveLength(0)
      expect(await screen.findByRole('alert')).toHaveTextContent(/couldn't include the attachment/i)
    })

    it('Forward is disabled until the message finishes loading', async () => {
      vi.mocked(fetch).mockImplementation(() => new Promise(() => {})) // never resolves
      render(<MessageView accountId="test" folder="INBOX" uid={1} />)

      fireEvent.click(screen.getByRole('button', { name: 'More actions' }))
      expect(await screen.findByRole('menuitem', { name: /forward/i })).toHaveAttribute('data-disabled')
    })
  })

  describe('download', () => {
    it('downloads the whole-message endpoint via downloadAuthorizedFile (not a bare href)', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(textResponse(200, 'Subject: Hello\n\nBody.'))
      mockedDownloadAuthorizedFile.mockResolvedValueOnce(undefined)

      render(<MessageView accountId="test" folder="INBOX" uid={42} />)

      await waitFor(() => expect(screen.getByText('Body.')).toBeInTheDocument())
      fireEvent.click(screen.getByRole('button', { name: 'More actions' }))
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
      fireEvent.click(screen.getByRole('button', { name: 'More actions' }))
      fireEvent.click(await screen.findByRole('menuitem', { name: /download/i }))

      expect(await screen.findByRole('alert')).toHaveTextContent(/couldn't download this message/i)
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
      fireEvent.click(screen.getByRole('button', { name: 'More actions' }))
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
      fireEvent.click(screen.getByRole('button', { name: 'More actions' }))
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
      fireEvent.click(screen.getByRole('button', { name: 'More actions' }))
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
      fireEvent.click(screen.getByRole('button', { name: 'More actions' }))
      await screen.findByRole('menuitem', { name: /copy to folder/i })
      expect(screen.queryByRole('menuitem', { name: /permanently delete/i })).not.toBeInTheDocument()
    })

    it('shows "Permanently delete" behind a confirmation when viewing Trash, and does nothing on cancel', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(textResponse(200, 'Subject: Hi\n\nBody.'))

      render(<MessageView accountId="test" folder="Trash" uid={1} specialFolders={bothSpecialFolders} />)

      await waitFor(() => expect(screen.getByText('Body.')).toBeInTheDocument())
      fireEvent.click(screen.getByRole('button', { name: 'More actions' }))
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
      fireEvent.click(screen.getByRole('button', { name: 'More actions' }))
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
      fireEvent.click(screen.getByRole('button', { name: 'More actions' }))
      fireEvent.click(await screen.findByRole('menuitem', { name: /permanently delete/i }))
      fireEvent.click(await screen.findByRole('button', { name: 'Permanently delete' }))

      await waitFor(() => expect(screen.getByText(/^Server unreachable$/)).toBeInTheDocument())
      expect(screen.getByText('Permanently delete this message?')).toBeInTheDocument()
    })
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
