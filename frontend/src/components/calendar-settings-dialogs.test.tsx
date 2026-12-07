/** Linking a calendar account and subscribing to a calendar link: what each form sends, and how the
 * server's refusals show. */
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { CalendarLink, CalendarSubscription } from '@eigenpost/api/types'
import { LinkDialog, SubscriptionDialog } from '@/components/calendar-settings-dialogs'
import { ApiError, createCalendarLink, createCalendarSubscription } from '@/lib/api'

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return { ...actual, createCalendarLink: vi.fn(), createCalendarSubscription: vi.fn() }
})

const LINK: CalendarLink = {
  id: 'link-1',
  address: 'alice@example.com',
  url: 'https://dav.example.com/calendars/alice/',
  username: 'alice',
  status: 'ok',
}

const SUBSCRIPTION: CalendarSubscription = {
  id: 'sub-1',
  url: 'https://example.org/holidays.ics',
  name: 'Holidays',
  color: 'red',
  stale: false,
  fetchedAt: '2026-12-06T10:00:00Z',
}

function renderLink() {
  const onClose = vi.fn()
  const onLinked = vi.fn()
  render(<LinkDialog onClose={onClose} onLinked={onLinked} />)
  return { dialog: screen.getByRole('dialog', { name: 'Link a calendar' }), onLinked }
}

function renderSubscribe() {
  const onClose = vi.fn()
  const onSaved = vi.fn()
  render(<SubscriptionDialog subscription={null} onClose={onClose} onSaved={onSaved} />)
  return { dialog: screen.getByRole('dialog', { name: 'Subscribe to a calendar' }), onSaved }
}

function type(dialog: HTMLElement, label: string, value: string) {
  fireEvent.change(within(dialog).getByLabelText(label), { target: { value } })
}

beforeEach(() => {
  vi.mocked(createCalendarLink).mockReset()
  vi.mocked(createCalendarSubscription).mockReset()
})

describe('LinkDialog', () => {
  it('links with the address and password, the address as the user name and the server found by itself', async () => {
    vi.mocked(createCalendarLink).mockResolvedValue(LINK)
    const { dialog, onLinked } = renderLink()

    expect(within(dialog).queryByLabelText('Server address')).not.toBeInTheDocument()
    type(dialog, 'Email address', ' alice@example.com ')
    type(dialog, 'Password', 'app-password')
    fireEvent.click(within(dialog).getByRole('button', { name: 'Link' }))

    await waitFor(() =>
      expect(createCalendarLink).toHaveBeenCalledWith({
        address: 'alice@example.com',
        password: 'app-password',
        username: 'alice@example.com',
        url: '',
      }),
    )
    await waitFor(() => expect(onLinked).toHaveBeenCalledWith(LINK))
  })

  it('shows a refused sign-in at the password, then sends the server address and user name typed', async () => {
    vi.mocked(createCalendarLink)
      .mockRejectedValueOnce(new ApiError({ status: 422, code: 'sign_in_failed', message: 'Wrong address or password' }))
      .mockResolvedValueOnce(LINK)
    const { dialog, onLinked } = renderLink()

    type(dialog, 'Email address', 'alice@example.com')
    type(dialog, 'Password', 'wrong')
    fireEvent.click(within(dialog).getByRole('button', { name: 'Link' }))

    expect(await within(dialog).findByText('Wrong address or password')).toBeInTheDocument()
    expect(within(dialog).getByLabelText('Password')).toHaveAttribute('aria-invalid', 'true')
    expect(within(dialog).getByLabelText('User name')).toHaveValue('alice@example.com')
    expect(onLinked).not.toHaveBeenCalled()

    type(dialog, 'Server address', 'https://dav.example.com/')
    type(dialog, 'User name', 'alice')
    type(dialog, 'Password', 'app-password')
    fireEvent.click(within(dialog).getByRole('button', { name: 'Link' }))

    await waitFor(() =>
      expect(createCalendarLink).toHaveBeenLastCalledWith({
        address: 'alice@example.com',
        password: 'app-password',
        username: 'alice',
        url: 'https://dav.example.com/',
      }),
    )
    await waitFor(() => expect(onLinked).toHaveBeenCalledWith(LINK))
  })

  it('says so when the account is already linked', async () => {
    vi.mocked(createCalendarLink).mockRejectedValue(new ApiError({ status: 409, code: 'link_exists', message: 'Already linked' }))
    const { dialog, onLinked } = renderLink()

    type(dialog, 'Email address', 'alice@example.com')
    type(dialog, 'Password', 'app-password')
    fireEvent.click(within(dialog).getByRole('button', { name: 'Link' }))

    expect(await within(dialog).findByText('Already linked')).toBeInTheDocument()
    expect(onLinked).not.toHaveBeenCalled()
  })
})

describe('SubscriptionDialog', () => {
  it('subscribes with the link, the name and the colour chosen', async () => {
    vi.mocked(createCalendarSubscription).mockResolvedValue(SUBSCRIPTION)
    const { dialog, onSaved } = renderSubscribe()

    expect(within(dialog).getByRole('radio', { name: 'Blue' })).toBeChecked()
    type(dialog, 'Link', ' https://example.org/holidays.ics ')
    type(dialog, 'Name', 'Holidays ')
    fireEvent.click(within(dialog).getByRole('radio', { name: 'Red' }))
    fireEvent.click(within(dialog).getByRole('button', { name: 'Subscribe' }))

    await waitFor(() =>
      expect(createCalendarSubscription).toHaveBeenCalledWith({
        url: 'https://example.org/holidays.ics',
        name: 'Holidays',
        color: 'red',
      }),
    )
    await waitFor(() => expect(onSaved).toHaveBeenCalledWith(SUBSCRIPTION))
  })

  it('shows an existing subscription at the link', async () => {
    vi.mocked(createCalendarSubscription).mockRejectedValue(
      new ApiError({ status: 409, code: 'subscription_exists', message: 'Already subscribed' }),
    )
    const { dialog, onSaved } = renderSubscribe()

    type(dialog, 'Link', 'https://example.org/holidays.ics')
    type(dialog, 'Name', 'Holidays')
    fireEvent.click(within(dialog).getByRole('button', { name: 'Subscribe' }))

    expect(await within(dialog).findByText('Already subscribed')).toBeInTheDocument()
    expect(within(dialog).getByLabelText('Link')).toHaveAttribute('aria-invalid', 'true')
    expect(onSaved).not.toHaveBeenCalled()
  })

  it('shows a refused address at the link', async () => {
    // A private or loopback address is refused as one that couldn't be fetched.
    vi.mocked(createCalendarSubscription).mockRejectedValue(
      new ApiError({ status: 422, code: 'feed_unreachable', message: "Couldn't open the link" }),
    )
    const { dialog, onSaved } = renderSubscribe()

    type(dialog, 'Link', 'http://127.0.0.1/holidays.ics')
    type(dialog, 'Name', 'Holidays')
    fireEvent.click(within(dialog).getByRole('button', { name: 'Subscribe' }))

    expect(await within(dialog).findByText("Couldn't open the link")).toBeInTheDocument()
    expect(within(dialog).getByLabelText('Link')).toHaveAttribute('aria-invalid', 'true')
    expect(onSaved).not.toHaveBeenCalled()
  })
})
