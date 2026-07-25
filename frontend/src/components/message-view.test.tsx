import { render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { MessageView } from '@/components/message-view'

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

  it('streams and renders the message body text for the given uid', async () => {
    vi.mocked(fetch).mockResolvedValueOnce(
      textResponse(200, 'From: a@example.com\nSubject: Hi\n\nHello world.'),
    )

    render(<MessageView accountId="test" folder="INBOX" uid={42} />)

    expect(fetch).toHaveBeenCalledWith(
      `${import.meta.env.VITE_API_BASE_URL}/api/v1/accounts/test/folders/INBOX/messages/42/parts/-`,
      expect.objectContaining({ signal: expect.anything() }),
    )

    await waitFor(() => expect(screen.getByText(/hello world/i)).toBeInTheDocument())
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
    expect(screen.getByText(/mail server unreachable/i)).toBeInTheDocument()
  })

  it('renders a distinct message for not_found', async () => {
    vi.mocked(fetch).mockResolvedValueOnce(
      jsonErrorResponse(404, { error: 'not_found', message: 'nope' }),
    )

    render(<MessageView accountId="test" folder="INBOX" uid={1} />)

    await waitFor(() => expect(screen.getByText(/message not found/i)).toBeInTheDocument())
  })
})
