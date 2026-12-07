/** MessageView: reply, reply-all and forward, download, print, copy and permanent delete. */
import { screen, waitFor, fireEvent, within } from '@testing-library/react'
import type { ComponentProps } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { MessageView } from '@/components/message-view'
import { installMatchMedia } from '@/test-utils/match-media'
import type { MessageStructureHeaders } from '@eigenpost/api/types'
import type { ComposeInitialValues } from '@/components/compose-view'
import { attributionLine } from '@/lib/reply'
import {
  allFolders,
  attachment,
  BASE,
  bothSpecialFolders,
  findBottomMessage,
  htmlPart,
  inlineImage,
  moreButton,
  render,
  requested,
  serve,
  textMessage,
  textPart,
  type FakePart,
  type FakeMessage,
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
