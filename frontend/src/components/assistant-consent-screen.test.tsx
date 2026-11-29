import { render, screen, fireEvent, waitFor } from '@testing-library/react'
import { MemoryRouter, Route, Routes } from 'react-router'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { AssistantConsentScreen } from '@/components/assistant-consent-screen'
import { ApiError } from '@/lib/api'
import type { ConsentRequest } from '@/lib/api-types'

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return {
    ...actual,
    getConsentRequest: vi.fn(),
    approveConsentRequest: vi.fn(),
    denyConsentRequest: vi.fn(),
  }
})

import { approveConsentRequest, denyConsentRequest, getConsentRequest } from '@/lib/api'

const REQUEST: ConsentRequest = {
  client: { name: 'Claude', uri: 'https://assistant.example.net', redirectHost: 'assistant.example.net' },
  accounts: [
    { id: 'acc-1', address: 'alice@example.com' },
    { id: 'acc-2', address: 'bob@example.org' },
  ],
}

// jsdom can't navigate away; the screen leaves through `location.assign`, so that is what's watched.
const assign = vi.fn()

function renderConsent(search = '?request=req-1') {
  return render(
    <MemoryRouter initialEntries={[`/assistants/consent${search}`]}>
      <Routes>
        <Route path="/assistants/consent" element={<AssistantConsentScreen />} />
        <Route path="/" element={<div>Mailbox root</div>} />
      </Routes>
    </MemoryRouter>,
  )
}

describe('AssistantConsentScreen', () => {
  beforeEach(() => {
    vi.mocked(getConsentRequest).mockReset()
    vi.mocked(approveConsentRequest).mockReset()
    vi.mocked(denyConsentRequest).mockReset()
    assign.mockReset()
    vi.stubGlobal('location', { ...window.location, assign })
  })

  afterEach(() => {
    vi.unstubAllGlobals()
  })

  it('loads the request and shows the client, where it returns to and the accounts', async () => {
    vi.mocked(getConsentRequest).mockResolvedValue(REQUEST)
    renderConsent()

    expect(await screen.findByRole('heading', { name: 'Connect Claude' })).toBeInTheDocument()
    expect(getConsentRequest).toHaveBeenCalledWith('req-1')
    expect(screen.getByText('Returns to assistant.example.net')).toBeInTheDocument()
    expect(screen.getByRole('checkbox', { name: 'alice@example.com' })).not.toBeChecked()
    expect(screen.getByRole('checkbox', { name: 'bob@example.org' })).not.toBeChecked()
    expect(screen.getByRole('button', { name: 'Read' })).toHaveAttribute('aria-pressed', 'true')
  })

  it('approve sends the chosen accounts and permission and goes to the redirect', async () => {
    vi.mocked(getConsentRequest).mockResolvedValue(REQUEST)
    vi.mocked(approveConsentRequest).mockResolvedValue({
      redirect: 'https://assistant.example.net/callback?code=c0de&state=s1&iss=https%3A%2F%2Fmail.example.com',
    })
    renderConsent()

    fireEvent.click(await screen.findByRole('checkbox', { name: 'bob@example.org' }))
    fireEvent.click(screen.getByRole('button', { name: 'Read and draft' }))
    fireEvent.click(screen.getByRole('button', { name: 'Approve' }))

    await waitFor(() =>
      expect(approveConsentRequest).toHaveBeenCalledWith('req-1', { accountIds: ['acc-2'], permission: 'draft' }),
    )
    await waitFor(() =>
      expect(assign).toHaveBeenCalledWith(
        'https://assistant.example.net/callback?code=c0de&state=s1&iss=https%3A%2F%2Fmail.example.com',
      ),
    )
    expect(denyConsentRequest).not.toHaveBeenCalled()
  })

  it('approve with no account chosen asks for one and sends nothing', async () => {
    vi.mocked(getConsentRequest).mockResolvedValue(REQUEST)
    renderConsent()

    fireEvent.click(await screen.findByRole('button', { name: 'Approve' }))

    expect(await screen.findByRole('alert')).toHaveTextContent('Choose at least one account.')
    expect(approveConsentRequest).not.toHaveBeenCalled()
  })

  it('starts with the only account chosen when there is one', async () => {
    vi.mocked(getConsentRequest).mockResolvedValue({ ...REQUEST, accounts: [REQUEST.accounts[0]] })
    vi.mocked(approveConsentRequest).mockResolvedValue({ redirect: 'https://assistant.example.net/callback?code=c0de' })
    renderConsent()

    expect(await screen.findByRole('checkbox', { name: 'alice@example.com' })).toBeChecked()
    fireEvent.click(screen.getByRole('button', { name: 'Approve' }))

    await waitFor(() =>
      expect(approveConsentRequest).toHaveBeenCalledWith('req-1', { accountIds: ['acc-1'], permission: 'read' }),
    )
  })

  it('deny goes to its redirect', async () => {
    vi.mocked(getConsentRequest).mockResolvedValue(REQUEST)
    vi.mocked(denyConsentRequest).mockResolvedValue({
      redirect: 'https://assistant.example.net/callback?error=access_denied&state=s1',
    })
    renderConsent()

    fireEvent.click(await screen.findByRole('button', { name: 'Deny' }))

    await waitFor(() => expect(denyConsentRequest).toHaveBeenCalledWith('req-1'))
    await waitFor(() =>
      expect(assign).toHaveBeenCalledWith('https://assistant.example.net/callback?error=access_denied&state=s1'),
    )
    expect(approveConsentRequest).not.toHaveBeenCalled()
  })

  it('never leaves for a redirect that is not a web address', async () => {
    vi.mocked(getConsentRequest).mockResolvedValue(REQUEST)
    vi.mocked(denyConsentRequest).mockResolvedValue({ redirect: 'javascript:alert(1)' })
    renderConsent()

    fireEvent.click(await screen.findByRole('button', { name: 'Deny' }))

    expect(await screen.findByText('Something went wrong. Please try again.')).toBeInTheDocument()
    expect(assign).not.toHaveBeenCalled()
  })

  it('shows the expired state for request_expired', async () => {
    vi.mocked(getConsentRequest).mockRejectedValue(new ApiError({ status: 404, code: 'request_expired', message: 'gone' }))
    renderConsent()

    expect(await screen.findByText('This request has expired.')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Approve' })).not.toBeInTheDocument()
    fireEvent.click(screen.getByRole('link', { name: 'Open mail' }))
    expect(await screen.findByText('Mailbox root')).toBeInTheDocument()
  })

  it('shows the expired state when the request runs out while answering', async () => {
    vi.mocked(getConsentRequest).mockResolvedValue(REQUEST)
    vi.mocked(approveConsentRequest).mockRejectedValue(new ApiError({ status: 404, code: 'request_expired', message: 'gone' }))
    renderConsent()

    fireEvent.click(await screen.findByRole('checkbox', { name: 'alice@example.com' }))
    fireEvent.click(screen.getByRole('button', { name: 'Approve' }))

    expect(await screen.findByText('This request has expired.')).toBeInTheDocument()
    expect(assign).not.toHaveBeenCalled()
  })

  it('shows the expired state without asking when the link has no request', async () => {
    renderConsent('')

    expect(await screen.findByText('This request has expired.')).toBeInTheDocument()
    expect(getConsentRequest).not.toHaveBeenCalled()
  })

  it('shows invalid_accounts from the server on the accounts', async () => {
    vi.mocked(getConsentRequest).mockResolvedValue(REQUEST)
    vi.mocked(approveConsentRequest).mockRejectedValue(
      new ApiError({ status: 400, code: 'invalid_accounts', message: 'accountIds: not yours' }),
    )
    renderConsent()

    fireEvent.click(await screen.findByRole('checkbox', { name: 'alice@example.com' }))
    fireEvent.click(screen.getByRole('button', { name: 'Approve' }))

    const alert = await screen.findByRole('alert')
    expect(alert).toHaveTextContent('Choose at least one account.')
    const accounts = alert.closest('fieldset')
    expect(accounts).not.toBeNull()
    expect(accounts).toHaveAccessibleDescription('Choose at least one account.')
    expect(assign).not.toHaveBeenCalled()
  })
})
