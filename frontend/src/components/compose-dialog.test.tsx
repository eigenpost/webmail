import { render, screen, fireEvent } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { ComposeDialog } from '@/components/compose-dialog'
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
  fireEvent.change(screen.getByLabelText('From'), { target: { value: 'me@example.com' } })
  fireEvent.change(screen.getByLabelText('To'), { target: { value: 'a@example.com, b@example.com, c@example.com' } })
  fireEvent.change(screen.getByLabelText('Subject'), { target: { value: 'Hello' } })
  fireEvent.change(screen.getByLabelText('Message'), { target: { value: 'Body text' } })
}

describe('ComposeDialog', () => {
  it('submits with To/Cc/Bcc split, trimmed, and empty entries filtered out', () => {
    const send = vi.fn()
    mockedUseSendMessage.mockReturnValue(makeResult({ send }))

    render(<ComposeDialog accountId="test" open onOpenChange={vi.fn()} />)

    fillRequiredFields()
    // Cc/Bcc left blank entirely.
    fireEvent.click(screen.getByRole('button', { name: /send/i }))

    expect(send).toHaveBeenCalledWith({
      from: 'me@example.com',
      to: ['a@example.com', 'b@example.com', 'c@example.com'],
      cc: [],
      bcc: [],
      subject: 'Hello',
      textBody: 'Body text',
      attachments: [],
    })
  })

  it('maps selected files into attachments with filename/mimeType/content', () => {
    const send = vi.fn()
    mockedUseSendMessage.mockReturnValue(makeResult({ send }))

    render(<ComposeDialog accountId="test" open onOpenChange={vi.fn()} />)
    fillRequiredFields()

    const file = new File(['hello'], 'greeting.txt', { type: 'text/plain' })
    const fileInput = screen.getByLabelText('Attachments') as HTMLInputElement
    fireEvent.change(fileInput, { target: { files: [file] } })

    fireEvent.click(screen.getByRole('button', { name: /send/i }))

    expect(send).toHaveBeenCalledTimes(1)
    const message = send.mock.calls[0][0]
    expect(message.attachments).toEqual([{ filename: 'greeting.txt', mimeType: 'text/plain', content: file }])
  })

  it('disables the submit button and shows a pending indicator while sending', () => {
    mockedUseSendMessage.mockReturnValue(makeResult({ status: 'sending' }))

    render(<ComposeDialog accountId="test" open onOpenChange={vi.fn()} />)

    expect(screen.getByRole('button', { name: /sending/i })).toBeDisabled()
  })

  it('renders a full-success state distinctly, listing accepted recipients', () => {
    mockedUseSendMessage.mockReturnValue(
      makeResult({
        status: 'sent',
        result: { accepted: ['a@example.com'], rejected: {}, messageId: '<1@x>' },
      }),
    )

    render(<ComposeDialog accountId="test" open onOpenChange={vi.fn()} />)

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
        },
      }),
    )

    render(<ComposeDialog accountId="test" open onOpenChange={vi.fn()} />)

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

    render(<ComposeDialog accountId="test" open onOpenChange={vi.fn()} />)

    expect(screen.getByText(/server is unreachable/i)).toBeInTheDocument()
  })

  it('renders a distinct message for reauth_required send errors', () => {
    mockedUseSendMessage.mockReturnValue(
      makeResult({
        status: 'error',
        error: new ApiError({ status: 401, code: 'reauth_required', message: 'x' }),
      }),
    )

    render(<ComposeDialog accountId="test" open onOpenChange={vi.fn()} />)

    expect(screen.getByText(/sign in again/i)).toBeInTheDocument()
  })

  it('surfaces the server message inline for invalid_request errors', () => {
    mockedUseSendMessage.mockReturnValue(
      makeResult({
        status: 'error',
        error: new ApiError({ status: 400, code: 'invalid_request', message: 'subject is required' }),
      }),
    )

    render(<ComposeDialog accountId="test" open onOpenChange={vi.fn()} />)

    expect(screen.getByText('subject is required')).toBeInTheDocument()
  })

  it('surfaces the server message for send_rejected errors', () => {
    mockedUseSendMessage.mockReturnValue(
      makeResult({
        status: 'error',
        error: new ApiError({ status: 422, code: 'send_rejected', message: 'all recipients rejected' }),
      }),
    )

    render(<ComposeDialog accountId="test" open onOpenChange={vi.fn()} />)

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

    render(<ComposeDialog accountId="test" open onOpenChange={vi.fn()} />)

    expect(screen.getByText('bad@example.com: 550 no such user')).toBeInTheDocument()
  })

  it('calls reset() when the dialog is closed', () => {
    const reset = vi.fn()
    const onOpenChange = vi.fn()
    mockedUseSendMessage.mockReturnValue(makeResult({ reset }))

    render(<ComposeDialog accountId="test" open onOpenChange={onOpenChange} />)
    fireEvent.click(screen.getByRole('button', { name: /close/i }))

    expect(reset).toHaveBeenCalled()
    expect(onOpenChange).toHaveBeenCalledWith(false)
  })
})
