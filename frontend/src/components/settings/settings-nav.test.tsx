/** The list beside Settings and "Find a setting" above it. */
import { act, fireEvent, screen, within } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { AccountListItem } from '@eigenpost/api/types'
import { SettingsNav, type SettingsNavProps } from '@/components/settings/settings-nav'
import { SETTINGS_PAGES } from '@/lib/settings-index'
import { setLanguage } from '@/i18n'
import { renderSettings } from '@/test-utils/settings'

const ALICE: AccountListItem = { id: 'acct-1', imapUsername: 'alice', address: 'alice@example.com', isPrimary: true, credentialStatus: 'ok' }
const BOB: AccountListItem = { id: 'acct-2', imapUsername: 'bob', address: 'bob@example.org', isPrimary: false, credentialStatus: 'ok' }

function renderNav(props: Partial<SettingsNavProps> = {}) {
  renderSettings(
    <SettingsNav
      pages={SETTINGS_PAGES}
      accounts={[ALICE, BOB]}
      accountsError={null}
      onRetryAccounts={vi.fn()}
      onAddAccount={vi.fn()}
      {...props}
    />,
    { at: '/settings/general' },
  )
}

/** The one search field; named "Find a setting" in English. */
function search(): HTMLElement {
  return screen.getByRole('searchbox')
}

function type(text: string) {
  fireEvent.change(search(), { target: { value: text } })
}

/** The results shown, each as its name and where it is. */
function results(): Array<{ label: string; where: string; href: string | null }> {
  const list = document.getElementById(search().getAttribute('aria-controls') ?? '')
  if (list === null) return []
  return within(list)
    .queryAllByRole('link')
    .map((link) => {
      const [label, where] = Array.from(link.querySelectorAll('span > span')).map((span) => span.textContent ?? '')
      return { label, where, href: link.getAttribute('href') }
    })
}

describe('SettingsNav: the list', () => {
  it('lists the pages, then each account and Add account, marking the one open', () => {
    renderNav({ current: { page: 'reading' } })
    const nav = screen.getByRole('navigation', { name: 'Settings sections' })

    expect(within(nav).getByRole('link', { name: 'General' })).toHaveAttribute('href', '/settings/general')
    expect(within(nav).getByRole('link', { name: 'Reading' })).toHaveAttribute('aria-current', 'page')
    expect(within(nav).getByRole('link', { name: 'Security and devices' })).toHaveAttribute('href', '/settings/security')
    const accounts = within(nav).getByRole('region', { name: 'Accounts' })
    expect(within(accounts).getByRole('link', { name: 'bob@example.org' })).toHaveAttribute('href', '/settings/accounts/acct-2')
    expect(within(accounts).getByRole('button', { name: 'Add account' })).toBeInTheDocument()
  })

  it('flags an account whose sign-in needs updating', () => {
    renderNav({ accounts: [ALICE, { ...BOB, credentialStatus: 'needs_update' }] })
    expect(screen.getByRole('link', { name: /^bob@example\.org, needs update$/ })).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'alice@example.com' })).toBeInTheDocument()
  })

  it('Add account asks for one', () => {
    const onAddAccount = vi.fn()
    renderNav({ onAddAccount })
    fireEvent.click(screen.getByRole('button', { name: 'Add account' }))
    expect(onAddAccount).toHaveBeenCalledTimes(1)
  })

  it("says when accounts couldn't load, and Retry asks again", () => {
    const onRetryAccounts = vi.fn()
    renderNav({ accounts: null, accountsError: new Error(''), onRetryAccounts })

    const alert = screen.getByRole('alert')
    expect(alert).toHaveTextContent("Couldn't load accounts")
    fireEvent.click(within(alert).getByRole('button', { name: 'Retry' }))
    expect(onRetryAccounts).toHaveBeenCalledTimes(1)
  })
})

describe('SettingsNav: Find a setting', () => {
  afterEach(async () => {
    await setLanguage('en')
  })

  it('replaces the list with what matches while there is text, and says how many', () => {
    renderNav()
    expect(search()).toHaveAccessibleName('Find a setting')
    type('theme')

    expect(screen.queryByRole('link', { name: 'General' })).not.toBeInTheDocument()
    expect(results()[0]).toEqual({ label: 'Theme', where: 'General', href: '/settings/general#setting-theme' })
    expect(screen.getByText(`${results().length} ${results().length === 1 ? 'setting' : 'settings'} found`)).toBeInTheDocument()
  })

  it.each([
    ['vacation', 'Auto-reply', '/settings/accounts/acct-1/auto-reply'],
    ['spam', 'Junk', '/settings/accounts/acct-1/junk'],
    ['dark', 'Theme', '/settings/general#setting-theme'],
    ['2fa', 'Two-factor authentication', '/settings/security#setting-secondFactors'],
  ])('finds a setting by another word: "%s" finds %s', (query, label, href) => {
    renderNav()
    type(query)
    expect(results()).toContainEqual(expect.objectContaining({ label, href }))
  })

  it("finds an account's own pages under its address", () => {
    renderNav()
    type('bob junk')
    expect(results()).toEqual([{ label: 'Junk', where: 'bob@example.org', href: '/settings/accounts/acct-2/junk' }])
  })

  it('folds accents both ways', async () => {
    await act(() => setLanguage('fr'))
    renderNav()
    type('theme')
    expect(results()[0]).toEqual(expect.objectContaining({ label: 'Thème', href: '/settings/general#setting-theme' }))
    type('THÈME')
    expect(results()[0]).toEqual(expect.objectContaining({ label: 'Thème' }))
  })

  it('puts names that start with what was typed first, then names that hold it', () => {
    renderNav()
    type('pass')
    const labels = results().map((result) => result.label)
    expect(labels[0]).toBe('Password')
    expect(labels).toContain('App passwords')
    expect(labels.indexOf('Password')).toBeLessThan(labels.indexOf('App passwords'))
  })

  it("doesn't list an account's Password row on its own: it only leads to Security and devices", () => {
    renderNav()
    type('password')
    expect(results().filter((result) => result.label === 'Password')).toEqual([
      { label: 'Password', where: 'Security and devices', href: '/settings/security#setting-password' },
    ])
  })

  it('links a whole-page entry to its page, without a row', () => {
    renderNav()
    type('import')
    expect(results()).toContainEqual({ label: 'Import', where: 'Contacts', href: '/settings/contacts' })
  })

  it('finds nothing of a page left out', () => {
    renderNav({ pages: SETTINGS_PAGES.filter((page) => page !== 'assistants') })
    type('assistant')
    expect(results().filter((result) => result.where === 'Assistants')).toEqual([])
  })

  it('says when nothing matches', () => {
    renderNav()
    type('zzzz')
    expect(results()).toEqual([])
    expect(screen.getAllByText('No settings found').length).toBeGreaterThan(0)
  })

  it('Enter opens the first result and clears the field', () => {
    renderNav()
    type('vacation')
    fireEvent.keyDown(search(), { key: 'Enter' })

    expect(screen.getByTestId('location')).toHaveTextContent('/settings/accounts/acct-1/auto-reply')
    expect(search()).toHaveValue('')
    expect(screen.getByRole('link', { name: 'General' })).toBeInTheDocument()
  })

  it('Escape clears the field and brings the list back, and is kept from the page', () => {
    renderNav()
    type('theme')
    const escape = new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true })
    act(() => {
      search().dispatchEvent(escape)
    })

    expect(escape.defaultPrevented).toBe(true)
    expect(search()).toHaveValue('')
    expect(screen.getByRole('link', { name: 'General' })).toBeInTheDocument()
  })

  it('Ctrl+K goes to the field from anywhere', () => {
    renderNav()
    expect(search()).not.toHaveFocus()
    expect(search()).toHaveAttribute('aria-keyshortcuts', 'Control+K')

    fireEvent.keyDown(document.body, { key: 'k', ctrlKey: true })
    expect(search()).toHaveFocus()
  })

  it('leaves Ctrl+K to whatever used it first', () => {
    renderNav()
    const event = new KeyboardEvent('keydown', { key: 'k', ctrlKey: true, bubbles: true, cancelable: true })
    event.preventDefault()
    document.body.dispatchEvent(event)
    expect(search()).not.toHaveFocus()
  })
})

describe('SettingsNav on Apple devices', () => {
  afterEach(() => {
    // The own property shadowed jsdom's; without it the platform reads as before.
    Reflect.deleteProperty(navigator, 'platform')
    vi.resetModules()
  })

  it('takes ⌘K, not Ctrl+K', async () => {
    Object.defineProperty(navigator, 'platform', { value: 'MacIntel', configurable: true })
    // Which key it takes is read when the list is first loaded.
    vi.resetModules()
    const { SettingsNav: AppleNav } = await import('@/components/settings/settings-nav')
    const { renderSettings: renderAgain } = await import('@/test-utils/settings')
    renderAgain(<AppleNav pages={SETTINGS_PAGES} accounts={[]} accountsError={null} onRetryAccounts={vi.fn()} onAddAccount={vi.fn()} />)
    const field = screen.getByRole('searchbox', { name: 'Find a setting' })
    expect(field).toHaveAttribute('aria-keyshortcuts', 'Meta+K')

    fireEvent.keyDown(document.body, { key: 'k', ctrlKey: true })
    expect(field).not.toHaveFocus()
    fireEvent.keyDown(document.body, { key: 'k', metaKey: true })
    expect(field).toHaveFocus()
  })
})
