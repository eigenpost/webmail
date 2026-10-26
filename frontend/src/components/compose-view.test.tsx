import { render as rtlRender, screen, fireEvent, within, type RenderOptions } from '@testing-library/react'
import { createRef, useState, type ReactElement, type ReactNode } from 'react'
import { MemoryRouter, Route, Routes } from 'react-router'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { ComposeView, type ComposeHandle, type ComposeInitialValues, type ComposeViewProps } from '@/components/compose-view'
import { NotifyProvider } from '@/components/notice-host'
import { ApiError } from '@/lib/api'
import type { UseSendMessageResult } from '@/hooks/use-send-message'

vi.mock('@/hooks/use-send-message', () => ({
  useSendMessage: vi.fn(),
}))

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return { ...actual, saveDraft: vi.fn() }
})

import { useSendMessage } from '@/hooks/use-send-message'
import { saveDraft } from '@/lib/api'
import { PreferencesContext, type PreferencesValue } from '@/context/preferences-context'

const mockedUseSendMessage = vi.mocked(useSendMessage)

function makeResult(overrides: Partial<UseSendMessageResult>): UseSendMessageResult {
  return {
    status: 'idle',
    result: null,
    error: null,
    send: vi.fn(),
    reset: vi.fn(),
    ...overrides,
  }
}

/** These tests pin plain-text compose (spec 021 keeps it exactly as before); the
 * formatted editor's tests come after the owner's approval (tasks T019). */
const PLAIN_COMPOSE: PreferencesValue = {
  preferences: { composeFormat: 'plain' },
  setPreference: () => {},
  resetLayout: () => {},
}

/** Every render sits inside the app-level router and provider, as in the app. */
function AppProviders({ children }: { children: ReactNode }) {
  return (
    <MemoryRouter initialEntries={['/']}>
      <PreferencesContext.Provider value={PLAIN_COMPOSE}>
        <NotifyProvider>{children}</NotifyProvider>
      </PreferencesContext.Provider>
    </MemoryRouter>
  )
}

function render(ui: ReactElement, options?: RenderOptions) {
  return rtlRender(ui, { wrapper: AppProviders, ...options })
}

function renderCompose(props: Partial<ComposeViewProps> = {}) {
  return render(<ComposeView accountId="test" fromAddress="alice@example.com" onClose={vi.fn()} {...props} />)
}

/** The bottom message: the one notice with a Dismiss button. */
function expectBottomMessage(role: 'status' | 'alert', tone: string, text: string) {
  const notice = screen
    .getAllByRole(role)
    .find((element) => element.getAttribute('data-slot') === 'notice' && element.querySelector('[aria-label="Dismiss"]'))
  if (notice === undefined) throw new Error(`no bottom message with role ${role}`)
  expect(notice).toHaveAttribute('data-tone', tone)
  expect(notice.textContent).toBe(text)
  return notice
}

/** An inline compose error: no Dismiss button, and the only alert on screen. */
function expectInline(text: string) {
  const alerts = screen.getAllByRole('alert')
  expect(alerts).toHaveLength(1)
  const [inline] = alerts
  expect(inline).toHaveTextContent(text)
  expect(inline.querySelector('[aria-label="Dismiss"]')).toBeNull()
  return inline
}

function fillRequiredFields() {
  fireEvent.change(screen.getByLabelText('To'), { target: { value: 'a@example.com, b@example.com, c@example.com' } })
  fireEvent.change(screen.getByLabelText('Subject'), { target: { value: 'Hello' } })
  fireEvent.change(screen.getByLabelText('Message'), { target: { value: 'Body text' } })
}

describe('ComposeView', () => {
  it('submits with To/Cc/Bcc split, trimmed, and empty entries filtered out', () => {
    const send = vi.fn()
    mockedUseSendMessage.mockReturnValue(makeResult({ send }))

    render(<ComposeView accountId="test" fromAddress="alice@example.com" onClose={vi.fn()} />)

    fillRequiredFields()
    fireEvent.click(screen.getByRole('button', { name: /send/i }))

    expect(send).toHaveBeenCalledWith({
      from: 'alice@example.com',
      to: ['a@example.com', 'b@example.com', 'c@example.com'],
      cc: [],
      bcc: [],
      subject: 'Hello',
      textBody: 'Body text',
      attachments: [],
    })
  })

  it('reveals Cc/Bcc fields on demand', () => {
    mockedUseSendMessage.mockReturnValue(makeResult({}))

    render(<ComposeView accountId="test" fromAddress="alice@example.com" onClose={vi.fn()} />)

    expect(screen.queryByLabelText('Cc')).not.toBeInTheDocument()
    fireEvent.click(screen.getByText('Cc'))
    expect(screen.getByLabelText('Cc')).toBeInTheDocument()

    expect(screen.queryByLabelText('Bcc')).not.toBeInTheDocument()
    fireEvent.click(screen.getByText('Bcc'))
    expect(screen.getByLabelText('Bcc')).toBeInTheDocument()
  })

  it('maps files selected via the attach toolbar button into attachments', () => {
    const send = vi.fn()
    mockedUseSendMessage.mockReturnValue(makeResult({ send }))

    render(<ComposeView accountId="test" fromAddress="alice@example.com" onClose={vi.fn()} />)
    fillRequiredFields()

    const file = new File(['hello'], 'greeting.txt', { type: 'text/plain' })
    const fileInput = screen.getByLabelText('Attachments') as HTMLInputElement
    fireEvent.change(fileInput, { target: { files: [file] } })

    expect(screen.getByText('greeting.txt')).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: /send/i }))

    expect(send).toHaveBeenCalledTimes(1)
    const message = send.mock.calls[0][0]
    expect(message.attachments).toEqual([{ filename: 'greeting.txt', mimeType: 'text/plain', content: file }])
  })

  it('removes an attachment when its remove control is clicked', () => {
    mockedUseSendMessage.mockReturnValue(makeResult({}))

    render(<ComposeView accountId="test" fromAddress="alice@example.com" onClose={vi.fn()} />)

    const file = new File(['hello'], 'greeting.txt', { type: 'text/plain' })
    const fileInput = screen.getByLabelText('Attachments') as HTMLInputElement
    fireEvent.change(fileInput, { target: { files: [file] } })
    expect(screen.getByText('greeting.txt')).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: /remove greeting.txt/i }))
    expect(screen.queryByText('greeting.txt')).not.toBeInTheDocument()
  })

  it('disables the submit button and shows a pending indicator while sending', () => {
    mockedUseSendMessage.mockReturnValue(makeResult({ status: 'sending' }))

    render(<ComposeView accountId="test" fromAddress="alice@example.com" onClose={vi.fn()} />)

    expect(screen.getByRole('button', { name: /sending/i })).toBeDisabled()
  })

  /** Compose as App mounts it: `onClose` unmounts it. */
  function renderClosable(onClosed = vi.fn()) {
    function Host() {
      const [open, setOpen] = useState(true)
      return open ? (
        <ComposeView
          accountId="test"
          fromAddress="alice@example.com"
          onClose={() => {
            onClosed()
            setOpen(false)
          }}
        />
      ) : null
    }
    render(<Host />)
    return onClosed
  }

  it('closes compose after a full send and shows "Sent" as a success bottom message', () => {
    mockedUseSendMessage.mockReturnValue(
      makeResult({
        status: 'sent',
        result: { accepted: ['a@example.com'], rejected: {}, messageId: '<1@x>', sentCopy: 'saved', draftRemoved: null },
      }),
    )

    const onClosed = renderClosable()

    expect(onClosed).toHaveBeenCalledTimes(1)
    expect(screen.queryByRole('heading', { name: 'New message' })).not.toBeInTheDocument()
    expectBottomMessage('status', 'success', 'Sent')
  })

  it('treats a Sent copy kept by the server as a plain "Sent"', () => {
    mockedUseSendMessage.mockReturnValue(
      makeResult({
        status: 'sent',
        result: { accepted: ['a@example.com'], rejected: {}, messageId: '<1@x>', sentCopy: 'server', draftRemoved: null },
      }),
    )

    renderClosable()

    expectBottomMessage('status', 'success', 'Sent')
  })

  it('warns when the Sent copy failed, and still closes', () => {
    mockedUseSendMessage.mockReturnValue(
      makeResult({
        status: 'sent',
        result: {
          accepted: ['a@example.com'],
          rejected: {},
          messageId: '<1@x>',
          sentCopy: 'failed',
          sentCopyError: 'APPEND failed',
          draftRemoved: null,
        },
      }),
    )

    const onClosed = renderClosable()

    expect(onClosed).toHaveBeenCalledTimes(1)
    expectBottomMessage('alert', 'warning', 'Sent, but not saved to Sent')
  })

  it('keeps compose open after a partial send', () => {
    mockedUseSendMessage.mockReturnValue(
      makeResult({
        status: 'sent',
        result: {
          accepted: ['ok@example.com'],
          rejected: { 'bad@example.com': 'mailbox unavailable' },
          messageId: '<1@x>',
          sentCopy: 'saved',
          draftRemoved: null,
        },
      }),
    )

    const onClosed = renderClosable()

    expect(onClosed).not.toHaveBeenCalled()
    expect(screen.getByLabelText('To')).toBeInTheDocument()
  })

  it('reports the partial-send warning when a partial send also lost its Sent copy', () => {
    mockedUseSendMessage.mockReturnValue(
      makeResult({
        status: 'sent',
        result: {
          accepted: ['ok@example.com'],
          rejected: { 'bad@example.com': 'mailbox unavailable' },
          messageId: '<1@x>',
          sentCopy: 'failed',
          sentCopyError: 'APPEND failed',
          draftRemoved: null,
        },
      }),
    )

    renderCompose()

    expectBottomMessage('alert', 'warning', 'Not delivered to bad@example.com')
  })

  it('reports a partial send as one warning naming the rejected addresses, without reasons', () => {
    mockedUseSendMessage.mockReturnValue(
      makeResult({
        status: 'sent',
        result: {
          accepted: ['ok@example.com'],
          rejected: { 'bad@example.com': 'mailbox unavailable' },
          messageId: '<1@x>',
          sentCopy: 'saved',
          draftRemoved: null,
        },
      }),
    )

    renderCompose()

    const notice = expectBottomMessage('alert', 'warning', 'Not delivered to bad@example.com')
    expect(notice).not.toHaveTextContent('mailbox unavailable')
    expect(screen.getAllByRole('alert')).toHaveLength(1)
  })

  it('names the first three rejected addresses and counts the rest in a partial send', () => {
    mockedUseSendMessage.mockReturnValue(
      makeResult({
        status: 'sent',
        result: {
          accepted: ['ok@example.com'],
          rejected: {
            'a@example.com': '550 no such user',
            'b@example.com': '550 no such user',
            'c@example.com': '550 no such user',
            'd@example.com': '550 no such user',
            'e@example.com': '550 no such user',
          },
          messageId: '<1@x>',
          sentCopy: 'saved',
          draftRemoved: null,
        },
      }),
    )

    renderCompose()

    expectBottomMessage('alert', 'warning', 'Not delivered to a@example.com, b@example.com, c@example.com +2')
  })

  it('reports imap_unavailable as a danger bottom message and keeps the draft open', () => {
    mockedUseSendMessage.mockReturnValue(
      makeResult({
        status: 'error',
        error: new ApiError({ status: 502, code: 'imap_unavailable', message: 'x' }),
      }),
    )

    renderCompose({ initialValues: { to: 'bob@example.com', subject: 'Hello', body: 'Body text' } })

    expectBottomMessage('alert', 'danger', 'Server unreachable')
    expect(screen.getByLabelText('To')).toHaveValue('bob@example.com')
    expect(screen.getByLabelText('Subject')).toHaveValue('Hello')
    expect(screen.getByLabelText('Message')).toHaveValue('Body text')
  })

  it('reports reauth_required as a danger bottom message', () => {
    mockedUseSendMessage.mockReturnValue(
      makeResult({
        status: 'error',
        error: new ApiError({ status: 409, code: 'reauth_required', message: 'x' }),
      }),
    )

    renderCompose()

    expectBottomMessage('alert', 'danger', 'Sign in again')
  })

  it('reports other send failures with the server message as a danger bottom message', () => {
    mockedUseSendMessage.mockReturnValue(
      makeResult({
        status: 'error',
        error: new ApiError({ status: 500, code: 'internal_error', message: 'SMTP server closed the connection' }),
      }),
    )

    renderCompose()

    expectBottomMessage('alert', 'danger', 'SMTP server closed the connection')
    expect(screen.getByLabelText('To')).toBeInTheDocument()
  })

  it('reports smtp_not_configured as "No outgoing server" with a Settings action to the account', () => {
    mockedUseSendMessage.mockReturnValue(
      makeResult({
        status: 'error',
        error: new ApiError({ status: 409, code: 'smtp_not_configured', message: 'no outgoing server' }),
      }),
    )

    render(
      <Routes>
        <Route path="/" element={<ComposeView accountId="acct-1" fromAddress="alice@example.com" onClose={vi.fn()} />} />
        <Route path="/settings/accounts/acct-1" element={<p>Account acct-1 settings</p>} />
      </Routes>,
    )

    const notice = screen
      .getAllByRole('alert')
      .find((element) => element.getAttribute('data-slot') === 'notice' && element.querySelector('[aria-label="Dismiss"]'))
    if (notice === undefined) throw new Error('no bottom message')
    expect(notice).toHaveAttribute('data-tone', 'danger')
    // The text is the first cell of the notice's layout row; the action follows it.
    expect(notice.firstElementChild?.firstElementChild?.textContent).toBe('No outgoing server')

    fireEvent.click(within(notice).getByRole('button', { name: 'Settings' }))

    expect(screen.getByText('Account acct-1 settings')).toBeInTheDocument()
  })

  it('keeps invalid_request inline in compose (field validation)', () => {
    mockedUseSendMessage.mockReturnValue(
      makeResult({
        status: 'error',
        error: new ApiError({ status: 400, code: 'invalid_request', message: 'subject is required' }),
      }),
    )

    renderCompose()

    expectInline('subject is required')
  })

  it('keeps send_rejected inline under the recipients with per-address reasons', () => {
    mockedUseSendMessage.mockReturnValue(
      makeResult({
        status: 'error',
        error: new ApiError({
          status: 422,
          code: 'send_rejected',
          message: 'all recipients rejected',
          rejected: { 'bad@example.com': '550 no such user', 'bob@example.com': '552 mailbox full' },
        }),
      }),
    )

    renderCompose()

    const inline = expectInline('all recipients rejected')
    expect(inline).toHaveTextContent('bad@example.com: 550 no such user')
    expect(inline).toHaveTextContent('bob@example.com: 552 mailbox full')
    // Under the recipients, above Subject.
    const subject = screen.getByLabelText('Subject')
    expect(inline.compareDocumentPosition(subject) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    expect(screen.getByLabelText('To').compareDocumentPosition(inline) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
  })

  it('Close without onRequestClose calls reset() and onClose()', () => {
    const reset = vi.fn()
    const onClose = vi.fn()
    mockedUseSendMessage.mockReturnValue(makeResult({ reset }))

    render(<ComposeView accountId="test" fromAddress="alice@example.com" onClose={onClose} />)
    fireEvent.click(screen.getByRole('button', { name: 'Close' }))

    expect(reset).toHaveBeenCalled()
    expect(onClose).toHaveBeenCalledTimes(1)
  })

  it('Close with onRequestClose only asks, leaving the draft and onClose alone', () => {
    const reset = vi.fn()
    const onClose = vi.fn()
    const onRequestClose = vi.fn()
    mockedUseSendMessage.mockReturnValue(makeResult({ reset }))

    render(
      <ComposeView accountId="test" fromAddress="alice@example.com" onClose={onClose} onRequestClose={onRequestClose} />,
    )
    fireEvent.change(screen.getByLabelText('Message'), { target: { value: 'typed text' } })
    fireEvent.click(screen.getByRole('button', { name: 'Close' }))

    expect(onRequestClose).toHaveBeenCalledTimes(1)
    expect(onClose).not.toHaveBeenCalled()
    expect(reset).not.toHaveBeenCalled()
    expect(screen.getByLabelText('Message')).toHaveValue('typed text')
  })

  it('shows the account address as a read-only From and sends it', () => {
    const send = vi.fn()
    mockedUseSendMessage.mockReturnValue(makeResult({ send }))

    render(<ComposeView accountId="test" fromAddress="alice@example.com" onClose={vi.fn()} />)

    const from = screen.getByLabelText('From')
    expect(from).toHaveValue('alice@example.com')
    expect(from).toHaveAttribute('readonly')
    fireEvent.change(screen.getByLabelText('To'), { target: { value: 'bob@example.com' } })
    fireEvent.click(screen.getByRole('button', { name: /send/i }))

    expect(send).toHaveBeenCalledWith(expect.objectContaining({ from: 'alice@example.com' }))
  })

  it('reports the draft dirty once it differs from its initial values', () => {
    mockedUseSendMessage.mockReturnValue(makeResult({}))
    const onDirtyChange = vi.fn()

    render(
      <ComposeView
        accountId="test"
        fromAddress="alice@example.com"
        onClose={vi.fn()}
        initialValues={{ to: 'bob@example.com', subject: 'Re: Hello' }}
        onDirtyChange={onDirtyChange}
      />,
    )
    expect(onDirtyChange).toHaveBeenLastCalledWith(false)

    fireEvent.change(screen.getByLabelText('Subject'), { target: { value: 'Re: Hello!' } })
    expect(onDirtyChange).toHaveBeenLastCalledWith(true)

    fireEvent.change(screen.getByLabelText('Subject'), { target: { value: 'Re: Hello' } })
    expect(onDirtyChange).toHaveBeenLastCalledWith(false)
  })

  it('shows the new initial values when remounted with a new key (Forward after Reply)', () => {
    mockedUseSendMessage.mockReturnValue(makeResult({}))

    const { rerender } = render(
      <ComposeView
        key={1}
        accountId="test"
        fromAddress="alice@example.com"
        onClose={vi.fn()}
        initialValues={{ to: 'bob@example.com', subject: 'Re: Hello' }}
      />,
    )
    expect(screen.getByLabelText('Subject')).toHaveValue('Re: Hello')

    rerender(
      <ComposeView
        key={2}
        accountId="test"
        fromAddress="alice@example.com"
        onClose={vi.fn()}
        initialValues={{ subject: 'Fwd: Hello', body: 'quoted' }}
      />,
    )

    expect(screen.getByLabelText('Subject')).toHaveValue('Fwd: Hello')
    expect(screen.getByLabelText('To')).toHaveValue('')
  })

  describe('initialValues (reply pre-fill)', () => {
    it('pre-fills To/Subject/Message from initialValues', () => {
      mockedUseSendMessage.mockReturnValue(makeResult({}))

      render(
        <ComposeView
          accountId="test"
          fromAddress="alice@example.com"
          onClose={vi.fn()}
          initialValues={{
            to: 'sender@example.com',
            subject: 'Re: Hello',
            body: 'On 1/1, sender@example.com wrote:\n> Hi',
          }}
        />,
      )

      expect(screen.getByLabelText('To')).toHaveValue('sender@example.com')
      expect(screen.getByLabelText('Subject')).toHaveValue('Re: Hello')
      expect(screen.getByLabelText('Message')).toHaveValue('On 1/1, sender@example.com wrote:\n> Hi')
    })

    it('pre-fills and shows Cc (already expanded, no toggle click needed) from initialValues.cc', () => {
      mockedUseSendMessage.mockReturnValue(makeResult({}))

      render(
        <ComposeView
          accountId="test"
          fromAddress="alice@example.com"
          onClose={vi.fn()}
          initialValues={{ to: 'sender@example.com', cc: 'bob@example.com, carol@example.com', subject: 'Re: Hello' }}
        />,
      )

      expect(screen.getByLabelText('Cc')).toHaveValue('bob@example.com, carol@example.com')
    })

    it('seeds attachments from initialValues.attachments (Forward)', () => {
      mockedUseSendMessage.mockReturnValue(makeResult({}))
      const file = new File(['pdf bytes'], 'report.pdf', { type: 'application/pdf' })

      render(
        <ComposeView
          accountId="test"
          fromAddress="alice@example.com"
          onClose={vi.fn()}
          initialValues={{ subject: 'Fwd: Hello', body: 'quoted', attachments: [file] }}
        />,
      )

      expect(screen.getByText('report.pdf')).toBeInTheDocument()
    })

    it('leaves fields blank when no initialValues are given (plain compose, not reply)', () => {
      mockedUseSendMessage.mockReturnValue(makeResult({}))

      render(<ComposeView accountId="test" fromAddress="alice@example.com" onClose={vi.fn()} />)

      expect(screen.getByLabelText('To')).toHaveValue('')
      expect(screen.getByLabelText('Subject')).toHaveValue('')
      expect(screen.getByLabelText('Message')).toHaveValue('')
    })

    it('submits the pre-filled values unchanged when sent without edits', () => {
      const send = vi.fn()
      mockedUseSendMessage.mockReturnValue(makeResult({ send }))

      render(
        <ComposeView
          accountId="test"
          fromAddress="alice@example.com"
          onClose={vi.fn()}
          initialValues={{ to: 'sender@example.com', subject: 'Re: Hello', body: 'quoted body' }}
        />,
      )

      fireEvent.click(screen.getByRole('button', { name: /send/i }))

      expect(send).toHaveBeenCalledWith({
        from: 'alice@example.com',
        to: ['sender@example.com'],
        cc: [],
        bcc: [],
        subject: 'Re: Hello',
        textBody: 'quoted body',
        attachments: [],
      })
    })
  })

  describe('reply and forward fields (spec 018)', () => {
    const ref = { folder: 'INBOX', uid: 42, uidValidity: 7 }
    const reply: ComposeInitialValues = {
      to: 'bob@example.net',
      subject: 'Re: Lunch',
      body: 'quoted',
      inReplyTo: '<a@example.net>',
      references: ['<r1@example.net>', '<a@example.net>'],
      origin: { ...ref, action: 'reply' },
    }
    const forwardAsAttachment: ComposeInitialValues = {
      subject: 'Fwd: Lunch',
      body: '',
      inReplyTo: '<a@example.net>',
      references: ['<a@example.net>'],
      origin: { ...ref, action: 'forward' },
      attachOriginal: { ...ref, filename: 'Lunch.eml' },
    }

    it('Send carries the thread headers and the origin of a reply', () => {
      const send = vi.fn()
      mockedUseSendMessage.mockReturnValue(makeResult({ send }))
      renderCompose({ initialValues: reply })

      fireEvent.click(screen.getByRole('button', { name: /send/i }))

      expect(send).toHaveBeenCalledWith(
        expect.objectContaining({
          inReplyTo: '<a@example.net>',
          references: ['<r1@example.net>', '<a@example.net>'],
          origin: { folder: 'INBOX', uid: 42, uidValidity: 7, action: 'reply' },
          attachOriginal: undefined,
        }),
      )
    })

    it('Save draft keeps the thread headers and the attached original but not the origin', async () => {
      mockedUseSendMessage.mockReturnValue(makeResult({}))
      vi.mocked(saveDraft).mockResolvedValue({ uid: 3, folder: 'Drafts', attachments: [] })
      const ref2 = createRef<ComposeHandle>()
      renderCompose({ initialValues: forwardAsAttachment, ref: ref2 })

      await ref2.current?.saveDraft()

      expect(saveDraft).toHaveBeenCalledTimes(1)
      const draft = vi.mocked(saveDraft).mock.calls[0][1]
      expect(draft).toMatchObject({
        subject: 'Fwd: Lunch',
        inReplyTo: '<a@example.net>',
        references: ['<a@example.net>'],
        attachOriginal: ref,
      })
      expect(draft.origin).toBeUndefined()
    })

    it('shows the original as an attachment chip and sends it as attachOriginal', () => {
      const send = vi.fn()
      mockedUseSendMessage.mockReturnValue(makeResult({ send }))
      renderCompose({ initialValues: forwardAsAttachment })

      const list = screen.getByRole('list', { name: 'Attachments' })
      expect(within(list).getByText('Lunch.eml')).toBeInTheDocument()
      fireEvent.change(screen.getByLabelText('To'), { target: { value: 'carol@example.org' } })
      fireEvent.click(screen.getByRole('button', { name: /send/i }))

      expect(send).toHaveBeenCalledWith(
        expect.objectContaining({
          subject: 'Fwd: Lunch',
          textBody: '',
          attachments: [],
          attachOriginal: ref,
          origin: { folder: 'INBOX', uid: 42, uidValidity: 7, action: 'forward' },
        }),
      )
    })

    it('removing the original’s chip drops attachOriginal and marks the draft edited', () => {
      const send = vi.fn()
      const onDirtyChange = vi.fn()
      mockedUseSendMessage.mockReturnValue(makeResult({ send }))
      renderCompose({ initialValues: forwardAsAttachment, onDirtyChange })
      expect(onDirtyChange).toHaveBeenLastCalledWith(false)

      fireEvent.click(screen.getByRole('button', { name: 'Remove Lunch.eml' }))

      expect(screen.queryByText('Lunch.eml')).not.toBeInTheDocument()
      expect(onDirtyChange).toHaveBeenLastCalledWith(true)
      fireEvent.click(screen.getByRole('button', { name: /send/i }))
      expect(send.mock.calls[0][0].attachOriginal).toBeUndefined()
    })
  })
})

describe('ComposeView focus on opening (spec 020 R13)', () => {
  const origin = (action: 'reply' | 'forward') => ({ folder: 'INBOX', uid: 7, uidValidity: 3, action })

  beforeEach(() => {
    mockedUseSendMessage.mockReturnValue(makeResult({}))
  })

  it('a new message starts in To', () => {
    renderCompose()
    expect(screen.getByLabelText('To')).toHaveFocus()
  })

  it('a reply starts in the body, above the quote', () => {
    renderCompose({
      initialValues: { to: 'bob@example.com', subject: 'Re: Hi', body: '\n\nOn Monday, Bob wrote:\n> hi', origin: origin('reply') },
    })

    const body = screen.getByLabelText('Message') as HTMLTextAreaElement
    expect(body).toHaveFocus()
    expect(body.selectionStart).toBe(0)
    expect(body.selectionEnd).toBe(0)
    expect(body.scrollTop).toBe(0)
  })

  it('a reply all starts in the body too', () => {
    renderCompose({
      initialValues: {
        to: 'bob@example.com',
        cc: 'carol@example.org',
        subject: 'Re: Hi',
        body: '\n\n> hi',
        origin: origin('reply'),
      },
    })

    const body = screen.getByLabelText('Message') as HTMLTextAreaElement
    expect(body).toHaveFocus()
    expect(body.selectionStart).toBe(0)
  })

  it('a reply to no one (own sent message) still starts in the body', () => {
    renderCompose({ initialValues: { subject: 'Re: Hi', body: '\n\n> hi', origin: origin('reply') } })
    expect(screen.getByLabelText('Message')).toHaveFocus()
  })

  it('a forward starts in To', () => {
    renderCompose({ initialValues: { subject: 'Fwd: Hi', body: '\n\n---------- Forwarded message', origin: origin('forward') } })
    expect(screen.getByLabelText('To')).toHaveFocus()
  })

  it('a draft without recipients starts in To', () => {
    renderCompose({ initialValues: { subject: 'Plans', body: 'Half written' } })
    expect(screen.getByLabelText('To')).toHaveFocus()
  })

  it('a draft with recipients starts in the body', () => {
    renderCompose({ initialValues: { to: 'bob@example.com', subject: 'Plans', body: 'Half written' } })
    const body = screen.getByLabelText('Message') as HTMLTextAreaElement
    expect(body).toHaveFocus()
    expect(body.selectionStart).toBe(0)
  })

  it('focuses once: a later render leaves focus where the person put it', () => {
    const { rerender } = renderCompose()
    const subject = screen.getByLabelText('Subject')
    subject.focus()

    rerender(<ComposeView accountId="test" fromAddress="alice@example.com" onClose={vi.fn()} isFullScreen={false} />)

    expect(subject).toHaveFocus()
  })
})
