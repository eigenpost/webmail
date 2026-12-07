/** Shared setup for the App test files: the signed-in session, the stubbed hooks, the viewport
 * and the helpers the tests share. Each file declares its own `vi.mock` calls. */
import { fireEvent, render, screen } from '@testing-library/react'
import { expect, vi } from 'vitest'
import App from '@/App'
import type { SessionContextValue } from '@/context/session-context'
import { installMatchMedia, type MatchMediaControl } from '@/test-utils/match-media'
import { useAccounts } from '@/hooks/use-accounts'
import { useFolders } from '@/hooks/use-folders'
import { useLiveFolder } from '@/hooks/use-live-folder'
import { useSendMessage } from '@/hooks/use-send-message'
import { useSession } from '@/hooks/use-session'
import { saveDraft } from '@/lib/api'
import { prefs, resetFakes } from './App.test-state'

export function makeSession(): SessionContextValue {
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

/** The current URL's path and query (the mailbox state lives in it). */
export const currentUrl = () => window.location.pathname + window.location.search

// The viewport: desktop (1280 px) unless a test sets another width.
let media: MatchMediaControl | null = null

/** Sets the viewport's width. */
export function setWidth(width: number) {
  media?.setWidth(width)
}

/** Every test's start: a signed-in user with one account, two folders and a desktop viewport. */
export function setUpApp() {
  media = installMatchMedia(1280)
  vi.mocked(saveDraft).mockReset().mockResolvedValue({ uid: 1, folder: 'Drafts', attachments: [] })
  window.history.pushState({}, '', '/')
  resetFakes()
  // Plain-text compose; formatted compose is tested after approval.
  window.localStorage.removeItem('imapio-preferences')
  savePreferences({ composeFormat: 'plain' })
  window.localStorage.removeItem('imapio-last-folder')
  // The tab's account, its opened messages and Back to Mail live in per-tab storage.
  window.sessionStorage.clear()
  window.localStorage.removeItem('imapio-last-account')
  vi.mocked(useSession).mockReturnValue(makeSession())
  vi.mocked(useAccounts).mockReturnValue({
    data: [{ id: 'acct-1', imapUsername: 'alice@example.com', isPrimary: true, credentialStatus: 'ok' }],
    error: null,
    loading: false,
    refetch: vi.fn(),
  })
  vi.mocked(useFolders).mockReturnValue({
    data: [
      { name: 'INBOX', delimiter: '/', attributes: [], uidValidity: 1, exists: 2, unseen: 0, uidNext: 1 },
      { name: 'Work', delimiter: '/', attributes: [], uidValidity: 1, exists: 0, unseen: 0, uidNext: 1 },
    ],
    specialFolders: { trash: null, archive: null },
    error: null,
    loading: false,
    refetch: vi.fn(),
    setFolderCounts: vi.fn(),
    subscriptionKnown: true,
  })
  vi.mocked(useLiveFolder).mockReturnValue({ status: null, reconnecting: false })
  vi.mocked(useSendMessage).mockReturnValue({
    status: 'idle',
    result: null,
    error: null,
    send: vi.fn(),
    reset: vi.fn(),
  })
}

export function tearDownApp() {
  media?.restore()
  media = null
}

export async function openReplyToFirstMessage() {
  render(<App />)
  fireEvent.click(await screen.findByRole('button', { name: 'Open message 1' }))
  fireEvent.click(screen.getByRole('button', { name: 'Reply' }))
  expect(screen.getByLabelText('Subject')).toHaveValue('Re: 1')
}

/** Saves `preferences` for the signed-in user, on the server and in this device's copy,
 * so they apply from the first render. */
export function savePreferences(preferences: Record<string, unknown>) {
  // These tests cover the per-message reading pane: conversations are off.
  const saved = { conversations: false, ...preferences }
  prefs.saved = saved
  window.localStorage.setItem('imapio-preferences', JSON.stringify({ prefs: saved, pending: {}, owner: 'user-1' }))
}

/** A key pressed with focus on the page (nothing focused). */
export function press(key: string, init: Partial<KeyboardEventInit> = {}) {
  fireEvent.keyDown(document.body, { key, ...init })
}
