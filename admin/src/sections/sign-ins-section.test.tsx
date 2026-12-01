/** Sign-ins: failed first by default, all on asking, in plain words. */
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { listDomains, listSignIns } from '@imapio/api'
import type { AdminSignIn } from '@imapio/api/types'
import { domain, pageLocation, renderPage } from '@/test-render'
import { SignInsSection } from '@/sections/sign-ins-section'

vi.mock('@imapio/api', () => import('@/test-api').then((m) => m.mockedApi()))

function signIn(rest: Partial<AdminSignIn>): AdminSignIn {
  return { address: 'bob@example.org', result: 'badcreds', at: '2026-11-30T10:00:00Z', firstAt: '2026-11-30T09:00:00Z', count: 1, remoteIp: '198.51.100.7', protocol: 'imap', mechanism: 'plain', userAgent: '', ...rest }
}

beforeEach(() => {
  vi.clearAllMocks()
  localStorage.clear()
  vi.mocked(listDomains).mockResolvedValue([domain('example.org')])
})

describe('Sign-ins', () => {
  it('shows failed sign-ins by default, with where from and how in plain words', async () => {
    vi.mocked(listSignIns).mockResolvedValue([
      signIn({ count: 12 }),
      signIn({ result: 'ok', protocol: 'webmail', userAgent: 'Mozilla/5.0 (X11; Linux x86_64) Gecko/20100101 Firefox/133.0' }),
    ])
    renderPage(<SignInsSection />, '/sign-ins')
    const table = await screen.findByRole('table', { name: 'Sign-ins' })
    expect(listSignIns).toHaveBeenCalledWith('failed', undefined)
    const rows = within(table).getAllByRole('row').slice(1)
    expect(rows[0]).toHaveTextContent('Wrong password')
    expect(rows[0]).toHaveTextContent('×12')
    expect(rows[0]).toHaveTextContent('Mail app')
    expect(rows[0]).toHaveTextContent('198.51.100.7')
    expect(rows[1]).toHaveTextContent('Signed in')
    expect(rows[1]).toHaveTextContent('Browser')
    expect(rows[1]).toHaveTextContent('Firefox')
  })

  it('shows all sign-ins on asking, kept in the address', async () => {
    const user = userEvent.setup()
    vi.mocked(listSignIns).mockResolvedValue([])
    renderPage(<SignInsSection />, '/sign-ins')
    expect(await screen.findByText('No failed sign-ins')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'All' }))
    await waitFor(() => expect(listSignIns).toHaveBeenLastCalledWith('all', undefined))
    expect(pageLocation().searchParams.get('show')).toBe('all')
  })

  it('asks only for the chosen domain’s sign-ins', async () => {
    vi.mocked(listSignIns).mockResolvedValue([])
    renderPage(<SignInsSection />, '/sign-ins?domain=example.org')
    await screen.findByText('No failed sign-ins')
    expect(listSignIns).toHaveBeenCalledWith('failed', 'example.org')
  })
})
