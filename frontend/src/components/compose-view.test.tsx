import { render, screen, fireEvent } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { ComposeView } from '@/components/compose-view'
import { ApiError } from '@/lib/api'
import type { UseSendMessageResult } from '@/hooks/use-send-message'

vi.mock('@/hooks/use-send-message', () => ({
  useSendMessage: vi.fn(),
}))

import { useSendMessage } from '@/hooks/use-send-message'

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

  it('renders a full-success state distinctly, listing accepted recipients', () => {
    mockedUseSendMessage.mockReturnValue(
      makeResult({
        status: 'sent',
        result: {
          accepted: ['a@example.com'],
          rejected: {},
          messageId: '<1@x>',
          sentCopy: 'saved',
          draftRemoved: null,
        },
      }),
    )

    render(<ComposeView accountId="test" fromAddress="alice@example.com" onClose={vi.fn()} />)

    expect(screen.getByRole('status')).toHaveTextContent(/sent successfully/i)
    expect(screen.getByRole('status')).toHaveTextContent('a@example.com')
    expect(screen.queryByLabelText('To')).not.toBeInTheDocument()
  })

  it('renders a partial-success state distinctly, listing accepted and rejected recipients with reasons', () => {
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

    render(<ComposeView accountId="test" fromAddress="alice@example.com" onClose={vi.fn()} />)

    const alert = screen.getByRole('alert')
    expect(alert).toHaveTextContent(/not to everyone/i)
    expect(alert).toHaveTextContent('ok@example.com')
    expect(alert).toHaveTextContent('bad@example.com')
    expect(alert).toHaveTextContent('mailbox unavailable')
  })

  it('renders a distinct message for imap_unavailable send errors', () => {
    mockedUseSendMessage.mockReturnValue(
      makeResult({
        status: 'error',
        error: new ApiError({ status: 502, code: 'imap_unavailable', message: 'x' }),
      }),
    )

    render(<ComposeView accountId="test" fromAddress="alice@example.com" onClose={vi.fn()} />)

    expect(screen.getByText(/server is unreachable/i)).toBeInTheDocument()
  })

  it('renders a distinct message for reauth_required send errors', () => {
    mockedUseSendMessage.mockReturnValue(
      makeResult({
        status: 'error',
        error: new ApiError({ status: 409, code: 'reauth_required', message: 'x' }),
      }),
    )

    render(<ComposeView accountId="test" fromAddress="alice@example.com" onClose={vi.fn()} />)

    expect(screen.getByText(/sign in again/i)).toBeInTheDocument()
  })

  it('surfaces the server message inline for invalid_request errors', () => {
    mockedUseSendMessage.mockReturnValue(
      makeResult({
        status: 'error',
        error: new ApiError({ status: 400, code: 'invalid_request', message: 'subject is required' }),
      }),
    )

    render(<ComposeView accountId="test" fromAddress="alice@example.com" onClose={vi.fn()} />)

    expect(screen.getByText('subject is required')).toBeInTheDocument()
  })

  it('surfaces the server message for send_rejected errors', () => {
    mockedUseSendMessage.mockReturnValue(
      makeResult({
        status: 'error',
        error: new ApiError({ status: 422, code: 'send_rejected', message: 'all recipients rejected' }),
      }),
    )

    render(<ComposeView accountId="test" fromAddress="alice@example.com" onClose={vi.fn()} />)

    expect(screen.getByText('all recipients rejected')).toBeInTheDocument()
  })

  it('lists per-recipient rejection reasons for send_rejected errors when provided', () => {
    mockedUseSendMessage.mockReturnValue(
      makeResult({
        status: 'error',
        error: new ApiError({
          status: 422,
          code: 'send_rejected',
          message: 'all recipients rejected',
          rejected: { 'bad@example.com': '550 no such user' },
        }),
      }),
    )

    render(<ComposeView accountId="test" fromAddress="alice@example.com" onClose={vi.fn()} />)

    expect(screen.getByText('bad@example.com: 550 no such user')).toBeInTheDocument()
  })

  it('calls reset() and onClose() when discarded', () => {
    const reset = vi.fn()
    const onClose = vi.fn()
    mockedUseSendMessage.mockReturnValue(makeResult({ reset }))

    render(<ComposeView accountId="test" fromAddress="alice@example.com" onClose={onClose} />)
    fireEvent.click(screen.getByRole('button', { name: /discard/i }))

    expect(reset).toHaveBeenCalled()
    expect(onClose).toHaveBeenCalledTimes(1)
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
})
