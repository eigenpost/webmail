import { render, screen, fireEvent } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { MemoryRouter, Route, Routes } from 'react-router'
import { SettingsView } from '@/components/settings-view'
import type { SessionContextValue } from '@/context/session-context'

vi.mock('@/components/account-settings-section', () => ({
  AccountSettingsSection: () => <div>Accounts section content</div>,
}))
vi.mock('@/components/folder-settings-section', () => ({
  FolderSettingsSection: () => <div>Folders section content</div>,
}))
vi.mock('@/components/two-factor-settings', () => ({
  TwoFactorSettings: () => <div>Security section content</div>,
}))
vi.mock('@/components/account-recovery-section', () => ({
  AccountRecoverySection: () => <div>Recovery section content</div>,
}))
vi.mock('@/hooks/use-session', () => ({
  useSession: vi.fn(),
}))

import { useSession } from '@/hooks/use-session'

const mockedUseSession = vi.mocked(useSession)

function makeSessionResult(overrides: Partial<SessionContextValue>): SessionContextValue {
  return {
    session: { status: 'authenticated', userId: 'user-1', isAdministrator: false, twoFactorEnabled: false },
    activeAccountId: 'acct-1',
    setAuthenticated: vi.fn(),
    setTwoFactorPending: vi.fn(),
    setUnauthenticated: vi.fn(),
    setActiveAccountId: vi.fn(),
    setTwoFactorEnabled: vi.fn(),
    ...overrides,
  }
}

function renderSettingsView() {
  return render(
    <MemoryRouter initialEntries={['/settings']}>
      <Routes>
        <Route path="/settings" element={<SettingsView />} />
        <Route path="/" element={<div>Mailbox root</div>} />
      </Routes>
    </MemoryRouter>,
  )
}

describe('SettingsView', () => {
  it('defaults to the Accounts section', () => {
    mockedUseSession.mockReturnValue(makeSessionResult({}))

    renderSettingsView()

    expect(screen.getByText('Accounts section content')).toBeInTheDocument()
    expect(screen.queryByText('Security section content')).not.toBeInTheDocument()
  })

  it('switches to the Folders section', () => {
    mockedUseSession.mockReturnValue(makeSessionResult({}))

    renderSettingsView()
    fireEvent.click(screen.getByRole('button', { name: 'Folders' }))

    expect(screen.getByText('Folders section content')).toBeInTheDocument()
    expect(screen.queryByText('Accounts section content')).not.toBeInTheDocument()
  })

  it('switches to the Security section', () => {
    mockedUseSession.mockReturnValue(makeSessionResult({}))

    renderSettingsView()
    fireEvent.click(screen.getByRole('button', { name: 'Security' }))

    expect(screen.getByText('Security section content')).toBeInTheDocument()
    expect(screen.queryByText('Accounts section content')).not.toBeInTheDocument()
  })

  it('hides the Recovery tab for a non-administrator', () => {
    mockedUseSession.mockReturnValue(
      makeSessionResult({
        session: { status: 'authenticated', userId: 'user-1', isAdministrator: false, twoFactorEnabled: false },
      }),
    )

    renderSettingsView()

    expect(screen.queryByRole('button', { name: 'Recovery' })).not.toBeInTheDocument()
  })

  it('shows and switches to the Recovery tab for an administrator', () => {
    mockedUseSession.mockReturnValue(
      makeSessionResult({
        session: { status: 'authenticated', userId: 'user-1', isAdministrator: true, twoFactorEnabled: false },
      }),
    )

    renderSettingsView()
    fireEvent.click(screen.getByRole('button', { name: 'Recovery' }))

    expect(screen.getByText('Recovery section content')).toBeInTheDocument()
  })

  it('links back to the mailbox root', () => {
    mockedUseSession.mockReturnValue(makeSessionResult({}))

    renderSettingsView()
    fireEvent.click(screen.getByRole('link', { name: /back to mail/i }))

    expect(screen.getByText('Mailbox root')).toBeInTheDocument()
  })
})
