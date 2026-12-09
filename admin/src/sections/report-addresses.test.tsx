/** Report addresses: what Save sends, a refused field named under it, and the mail server's own refusal in our words. */
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError, getReportAddresses, listDomains, listMailboxes, setReportAddresses } from '@eigenpost/api'
import { domain, renderPage } from '@/test-render'
import { ReportAddressesCard } from '@/sections/report-addresses'

vi.mock('@eigenpost/api', () => import('@/test-api').then((m) => m.mockedApi()))

const setup = () => userEvent.setup({ pointerEventsCheck: 0 })

beforeEach(() => {
  vi.clearAllMocks()
  localStorage.clear()
  vi.mocked(listDomains).mockResolvedValue([domain('example.org')])
  vi.mocked(listMailboxes).mockResolvedValue([{ address: 'alice@example.org', addresses: [], disabled: false, system: false }])
  vi.mocked(getReportAddresses).mockResolvedValue({
    dmarc: { address: 'dmarc@example.org', mailbox: 'alice@example.org' },
    tls: { address: 'tls@example.org', mailbox: 'alice@example.org' },
  })
})

function renderCard() {
  return renderPage(<ReportAddressesCard domain="example.org" />, '/domains/example.org/checks')
}

/** The DMARC address changed to `local`, then saved. */
async function changeAndSave(user: ReturnType<typeof setup>, local: string) {
  const dmarc = await screen.findByRole('group', { name: 'DMARC' })
  const address = within(dmarc).getByLabelText('Address')
  await user.clear(address)
  await user.type(address, local)
  await user.click(screen.getByRole('button', { name: 'Save' }))
}

describe('Report addresses', () => {
  it('saves the address on the domain with its mailbox, the other kind as it was', async () => {
    const user = setup()
    vi.mocked(setReportAddresses).mockResolvedValue(undefined)
    renderCard()
    await changeAndSave(user, 'reports')
    await waitFor(() =>
      expect(setReportAddresses).toHaveBeenCalledWith('example.org', {
        dmarc: { address: 'reports@example.org', mailbox: 'alice@example.org' },
        tls: { address: 'tls@example.org', mailbox: 'alice@example.org' },
      }),
    )
    expect(await screen.findByText('Report addresses saved')).toBeInTheDocument()
  })

  it.each([
    ['dmarc.address', 'DMARC', 'Address'],
    ['tls.address', 'TLS', 'Address'],
    ['dmarc.mailbox', 'DMARC', 'Mailbox'],
    ['tls.mailbox', 'TLS', 'Mailbox'],
  ])('shows a refusal of %s under that field', async (field, group, label) => {
    const user = setup()
    vi.mocked(setReportAddresses).mockRejectedValue(new ApiError({ status: 400, code: 'invalid_request', message: 'Not allowed here', field }))
    renderCard()
    await changeAndSave(user, 'reports')
    const control = within(screen.getByRole('group', { name: group })).getByLabelText(label)
    await waitFor(() => expect(control).toHaveAccessibleDescription('Not allowed here'))
    expect(control).toHaveAttribute('aria-invalid', 'true')
    await waitFor(() => expect(control).toHaveFocus())
    expect(screen.getAllByText('Not allowed here')).toHaveLength(1)
  })

  it('says the mail server refused the change, not in its words', async () => {
    const user = setup()
    vi.mocked(setReportAddresses).mockRejectedValue(new ApiError({ status: 400, code: 'invalid_request', message: 'mox: bad config' }))
    renderCard()
    await changeAndSave(user, 'reports')
    expect(await screen.findByText('The mail server refused the change.')).toBeInTheDocument()
    expect(screen.queryByText('mox: bad config')).not.toBeInTheDocument()
  })
})
