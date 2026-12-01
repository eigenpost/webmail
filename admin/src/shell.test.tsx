/** The admin app's frame: grouped sidebar, the user menu, the domain scope, the command menu, and bundled-only pages. */
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { getOverview, getSettings, listMailboxes, listUsers, logout } from '@imapio/api'
import { ADMIN_ADDRESS, currentUrl, domain, renderApp, signedInAdmin } from '@/test-render'
import { getTheme, setTheme } from '@/device-prefs'

vi.mock('@imapio/api', () => import('@/test-api').then((m) => m.mockedApi()))

const OVERVIEW = {
  counts: { domains: 2, mailboxes: 3, aliases: 1, administrators: 1, queued: 0 },
  attention: [],
  version: 'v0.0.15',
}

beforeEach(() => {
  vi.clearAllMocks()
  localStorage.clear()
  setTheme('system')
  signedInAdmin({ domains: [domain('example.org'), domain('example.net')] })
  vi.mocked(getOverview).mockResolvedValue(OVERVIEW)
  vi.mocked(listUsers).mockResolvedValue([])
})

function sidebar() {
  return screen.getByRole('navigation', { name: 'Administration' })
}

describe('Admin shell: the sidebar', () => {
  it('groups the sections under Mail, Access, Server and Appearance, Overview first', async () => {
    renderApp('/')
    const nav = await screen.findByRole('navigation', { name: 'Administration' })
    const links = within(nav).getAllByRole('link').map((link) => link.textContent)
    // The brand link first, then the sections in order.
    expect(links.slice(1)).toEqual([
      'Overview',
      'Domains',
      'Mailboxes',
      'Addresses',
      'Outgoing mail',
      'Move mail in',
      'Users',
      'Sign-in providers',
      'Deliverability',
      'Sign-ins',
      'Activity',
      'Settings',
      'Brand',
    ])
    for (const group of ['Mail', 'Access', 'Server', 'Appearance']) {
      expect(within(nav).getByText(group)).toBeInTheDocument()
    }
  })

  it('names the tab after the page', async () => {
    renderApp('/users')
    await screen.findByRole('navigation', { name: 'Administration' })
    await waitFor(() => expect(document.title).toMatch(/^Users · .* admin$/))
  })
})

describe('Admin shell: the user menu', () => {
  async function openMenu() {
    // Menus animate in; jsdom never ends the animation's pointer-events: none.
    const user = userEvent.setup({ pointerEventsCheck: 0 })
    renderApp('/')
    const trigger = await within(await screen.findByRole('navigation', { name: 'Administration' })).findByRole('button', { name: ADMIN_ADDRESS })
    await user.click(trigger)
    return { user, menu: await screen.findByRole('menu') }
  }

  it('opens with the person, Open webmail, Theme, Language, Sign out and the server version', async () => {
    // A label outside a menu group once crashed the whole menu on opening.
    const { menu } = await openMenu()
    expect(within(menu).getAllByText(ADMIN_ADDRESS).length).toBeGreaterThan(0)
    expect(within(menu).getByRole('menuitem', { name: 'Open webmail' })).toHaveAttribute('href', 'https://mail.example.org')
    expect(within(menu).getByRole('menuitem', { name: 'Theme' })).toBeInTheDocument()
    expect(within(menu).getByRole('menuitem', { name: 'Language' })).toBeInTheDocument()
    expect(within(menu).getByRole('menuitem', { name: 'Sign out' })).toBeInTheDocument()
    expect(within(menu).getByText('Mail server v0.0.15')).toBeInTheDocument()
  })

  it('switches the theme from its submenu, and the choice closes the menu', async () => {
    const { user, menu } = await openMenu()
    await user.click(within(menu).getByRole('menuitem', { name: 'Theme' }))
    const dark = await screen.findByRole('menuitemradio', { name: 'Dark' })
    expect(screen.getByRole('menuitemradio', { name: 'System' })).toHaveAttribute('aria-checked', 'true')
    expect(screen.getByRole('menuitemradio', { name: 'Light' })).toBeInTheDocument()
    dark.focus()
    await user.keyboard('{Enter}')
    expect(getTheme()).toBe('dark')
    expect(document.documentElement).toHaveClass('dark')
    await waitFor(() => expect(screen.queryByRole('menu')).not.toBeInTheDocument())
  })

  it('lists the languages in their own names', async () => {
    const { user, menu } = await openMenu()
    await user.click(within(menu).getByRole('menuitem', { name: 'Language' }))
    expect(await screen.findByRole('menuitemradio', { name: 'English' })).toHaveAttribute('aria-checked', 'true')
    expect(screen.getAllByRole('menuitemradio').length).toBeGreaterThan(5)
  })

  it('signs out, ending the session here', async () => {
    vi.mocked(logout).mockResolvedValue(undefined)
    const { user, menu } = await openMenu()
    await user.click(within(menu).getByRole('menuitem', { name: 'Sign out' }))
    await waitFor(() => expect(logout).toHaveBeenCalled())
    await waitFor(() => expect(currentUrl().pathname).toBe('/login'))
  })

  it('shows Open webmail disabled with the reason when no webmail address is set', async () => {
    signedInAdmin({ app: { webmailUrl: null } })
    const { menu } = await openMenu()
    const item = within(menu).getByRole('menuitem', { name: /Open webmail/ })
    expect(item).toHaveAttribute('aria-disabled', 'true')
    expect(within(item).getByText('No webmail address set')).toBeInTheDocument()
  })
})

describe('Admin shell: the domain scope', () => {
  it('keeps the chosen domain in the address and carries it to other pages', async () => {
    const user = userEvent.setup()
    renderApp('/')
    await user.click(await screen.findByRole('combobox', { name: 'Domain: All domains' }))
    await user.click(await screen.findByRole('option', { name: 'example.net' }))
    await waitFor(() => expect(currentUrl().searchParams.get('domain')).toBe('example.net'))

    await user.click(within(sidebar()).getByRole('link', { name: 'Users' }))
    await waitFor(() => expect(currentUrl().pathname).toBe('/users'))
    expect(currentUrl().searchParams.get('domain')).toBe('example.net')
    expect(screen.getByRole('combobox', { name: 'Domain: example.net' })).toBeInTheDocument()
  })

  it('remembers the domain on this device for the next visit', async () => {
    localStorage.setItem('imapio-admin-domain', 'example.net')
    renderApp('/users')
    await waitFor(() => expect(currentUrl().searchParams.get('domain')).toBe('example.net'))
  })

  it('a page for one domain picks one; a domain the server lacks is dropped', async () => {
    vi.mocked(listMailboxes).mockResolvedValue([])
    renderApp('/mailboxes?domain=gone.example.com')
    await waitFor(() => expect(currentUrl().searchParams.get('domain')).toBe('example.org'))
  })

  it('is not offered on a page that is the same for every domain', async () => {
    vi.mocked(getSettings).mockReturnValue(new Promise(() => {}))
    renderApp('/settings')
    const scope = await screen.findByRole('button', { name: /^Domain:/ })
    expect(scope).toHaveAttribute('aria-disabled', 'true')
    expect(scope).toHaveAccessibleDescription('Same for every domain')
  })
})

describe('Admin shell: the command menu', () => {
  it('opens on Ctrl+K and goes to a page', async () => {
    const user = userEvent.setup()
    vi.mocked(listMailboxes).mockResolvedValue([])
    renderApp('/')
    await screen.findByRole('navigation', { name: 'Administration' })
    await user.keyboard('{Control>}k{/Control}')
    const dialog = await screen.findByRole('dialog', { name: 'Go to' })
    await user.type(within(dialog).getByRole('combobox', { name: 'Search' }), 'Activity')
    await user.click(await within(dialog).findByRole('option', { name: 'Activity' }))
    await waitFor(() => expect(currentUrl().pathname).toBe('/activity'))
  })

  it('finds a mailbox by its address and opens its detail', async () => {
    const user = userEvent.setup()
    vi.mocked(listMailboxes).mockImplementation(async (name) =>
      name === 'example.net' ? [{ address: 'bob@example.net', addresses: [], disabled: false }] : [],
    )
    renderApp('/')
    await user.click(await screen.findByRole('button', { name: 'Search pages, domains and mailboxes' }))
    const dialog = await screen.findByRole('dialog', { name: 'Go to' })
    await user.type(within(dialog).getByRole('combobox', { name: 'Search' }), 'bob@')
    await user.click(await within(dialog).findByRole('option', { name: 'bob@example.net' }))
    await waitFor(() => expect(currentUrl().pathname).toBe('/mailboxes'))
    expect(currentUrl().searchParams.get('mailbox')).toBe('bob@example.net')
    expect(currentUrl().searchParams.get('domain')).toBe('example.net')
  })
})

describe('Admin shell: a server Imapio did not install', () => {
  beforeEach(() => {
    signedInAdmin({ app: { bundled: false, version: null } })
    vi.mocked(getSettings).mockReturnValue(new Promise(() => {}))
  })

  it('shows the mail-server pages in the sidebar disabled, with the reason', async () => {
    renderApp('/users')
    const nav = await screen.findByRole('navigation', { name: 'Administration' })
    for (const name of ['Domains', 'Mailboxes', 'Addresses', 'Outgoing mail', 'Deliverability', 'Sign-ins']) {
      const item = await within(nav).findByRole('button', { name })
      expect(item).toHaveAttribute('aria-disabled', 'true')
      expect(item).toHaveAccessibleDescription('Not available on this server')
    }
    for (const name of ['Users', 'Sign-in providers', 'Activity', 'Settings', 'Brand']) {
      expect(within(nav).getByRole('link', { name })).toBeInTheDocument()
    }
  })

  it('opens such a page by its address as its title and the reason', async () => {
    renderApp('/outgoing')
    expect(await screen.findByRole('heading', { name: 'Outgoing mail', level: 1 })).toBeInTheDocument()
    expect(await screen.findByText('Not available on this server')).toBeInTheDocument()
  })
})
