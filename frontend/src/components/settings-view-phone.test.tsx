import { fireEvent, render, screen, within } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { MemoryRouter, Route, Routes } from 'react-router'
import { SettingsView } from '@/components/settings-view'
import type { SessionContextValue } from '@/context/session-context'

vi.mock('@/hooks/use-layout-mode', () => ({ useLayoutMode: () => 'phone' }))
vi.mock('@/hooks/use-session', () => ({ useSession: vi.fn() }))
vi.mock('@/components/folder-settings-section', () => ({
  FolderSettingsSection: () => <h2>Folders section content</h2>,
}))

import { useSession } from '@/hooks/use-session'

function session(): SessionContextValue {
  return {
    session: { status: 'authenticated', userId: 'user-1', isAdministrator: false, twoFactorEnabled: false },
    activeAccountId: 'acct-1',
    setAuthenticated: vi.fn(),
    setTwoFactorPending: vi.fn(),
    setUnauthenticated: vi.fn(),
    setActiveAccountId: vi.fn(),
    adoptAccounts: vi.fn(),
    setTwoFactorEnabled: vi.fn(),
  }
}

function renderAt(path: string) {
  render(
    <MemoryRouter initialEntries={[path]}>
      <Routes>
        <Route path="/settings" element={<SettingsView />} />
        <Route path="/settings/:section" element={<SettingsView />} />
        <Route path="/" element={<div>Mailbox root</div>} />
      </Routes>
    </MemoryRouter>,
  )
}

describe('SettingsView on a phone', () => {
  beforeEach(() => {
    vi.mocked(useSession).mockReturnValue(session())
  })

  it('shows /settings as the sections in groups, each linking to its page', () => {
    renderAt('/settings')
    const nav = screen.getByRole('navigation', { name: 'Settings sections' })
    const groups = within(nav).getAllByRole('region')
    expect(groups.map((group) => within(group).getByRole('heading').textContent)).toEqual([
      'Mail',
      'People',
      'Account',
      'App',
    ])
    const mail = within(nav).getByRole('region', { name: 'Mail' })
    expect(within(mail).getByRole('link', { name: 'Folders' })).toHaveAttribute('href', '/settings/folders')
    expect(within(nav).getByRole('link', { name: 'Appearance' })).toHaveAttribute('href', '/settings/appearance')
    // No section opens on its own: the list is the page.
    expect(screen.queryByText('Folders section content')).not.toBeInTheDocument()
  })

  it('opens a section on its own page, with Back to the list and a heading for screen readers', () => {
    renderAt('/settings')
    fireEvent.click(screen.getByRole('link', { name: 'Folders' }))

    expect(screen.getByText('Folders section content')).toBeInTheDocument()
    expect(screen.queryByRole('navigation', { name: 'Settings sections' })).not.toBeInTheDocument()
    expect(screen.getByRole('heading', { level: 1, name: 'Folders' })).toHaveClass('sr-only')

    fireEvent.click(screen.getByRole('link', { name: 'Settings' }))
    expect(screen.getByRole('navigation', { name: 'Settings sections' })).toBeInTheDocument()
  })
})
