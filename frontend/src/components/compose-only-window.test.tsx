/** A compose window opened from a mail link, through an update reload. */
import { act, render, screen } from '@testing-library/react'
import { MemoryRouter, Route, Routes } from 'react-router'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ComposeOnlyWindow } from '@/components/compose-only-window'
import { NotifyProvider } from '@eigenpost/ui/components/notice-host'
import { PreferencesContext, type PreferencesValue } from '@/context/preferences-context'
import { saveOpenDraftsForUpdate } from '@/lib/update-drafts'

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return { ...actual, saveDraft: vi.fn() }
})
vi.mock('@/hooks/use-signatures', () => ({
  useSignatures: () => ({ data: [], error: null, refetch: () => {} }),
}))

import { saveDraft } from '@/lib/api'

const PLAIN_COMPOSE: PreferencesValue = {
  preferences: { composeFormat: 'plain' },
  setPreference: () => {},
  resetLayout: () => {},
  setFolderOrder: () => {},
  setNotifyFolders: () => {},
}

const accounts = [{ id: 'acct-1', imapUsername: 'bob@example.org', isPrimary: true, credentialStatus: 'ok' as const }]

function renderWindow(entry: string) {
  render(
    <MemoryRouter initialEntries={[entry]}>
      <PreferencesContext.Provider value={PLAIN_COMPOSE}>
        <NotifyProvider>
          <Routes>
            <Route path="/compose" element={<ComposeOnlyWindow accounts={accounts} accountId="acct-1" />} />
          </Routes>
        </NotifyProvider>
      </PreferencesContext.Provider>
    </MemoryRouter>,
  )
}

beforeEach(() => {
  vi.mocked(saveDraft).mockReset().mockResolvedValue({ uid: 77, folder: 'Drafts', attachments: [] })
  window.history.replaceState(null, '', '/compose')
})

afterEach(() => {
  window.history.replaceState(null, '', '/')
})

describe('ComposeOnlyWindow from a mail link', () => {
  it('saves the untouched message before an update, and the window reloads into its draft', async () => {
    renderWindow(`/compose?mailto=${encodeURIComponent('mailto:alice@example.com?subject=Hi')}`)
    expect(await screen.findByDisplayValue('Hi')).toBeInTheDocument()

    let result: Awaited<ReturnType<typeof saveOpenDraftsForUpdate>> | undefined
    await act(async () => {
      result = await saveOpenDraftsForUpdate()
    })
    expect(result).toEqual({ saved: true, reopen: [] })
    expect(saveDraft).toHaveBeenCalledTimes(1)
    expect(vi.mocked(saveDraft).mock.calls[0][1]).toMatchObject({ to: ['alice@example.com'], subject: 'Hi' })
    expect(window.location.pathname).toBe('/compose/draft/77')
  })

  it('an untouched new message without a link saves nothing', async () => {
    renderWindow('/compose')
    expect(await screen.findByLabelText('To')).toBeInTheDocument()
    await act(async () => {
      await saveOpenDraftsForUpdate()
    })
    expect(saveDraft).not.toHaveBeenCalled()
    expect(window.location.pathname).toBe('/compose')
  })
})
