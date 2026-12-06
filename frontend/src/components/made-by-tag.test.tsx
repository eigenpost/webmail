import { render, screen, within } from '@testing-library/react'
import type { ReactNode } from 'react'
import { MemoryRouter } from 'react-router'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { ComposeView } from '@/components/compose-view'
import { MessageRow, type MessageRowProps } from '@/components/message-list/row'
import { NotifyProvider } from '@eigenpost/ui/components/notice-host'
import { PreferencesContext, type PreferencesValue } from '@/context/preferences-context'
import { loadDraft } from '@/lib/draft-loader'
import type { MadeBy, MessageStructure, MessageSummary } from '@eigenpost/api/types'
import type { UseSendMessageResult } from '@/hooks/use-send-message'

vi.mock('@/hooks/use-send-message', () => ({
  useSendMessage: vi.fn(),
}))

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return { ...actual, saveDraft: vi.fn(), fetchStructure: vi.fn(), fetchMessagePart: vi.fn() }
})

import { useSendMessage } from '@/hooks/use-send-message'
import { fetchMessagePart, fetchStructure } from '@/lib/api'

const CLAUDE: MadeBy = { connectionId: 'c2', name: 'Claude' }

function draftRow(madeBy: MadeBy | null | undefined): MessageSummary {
  return {
    uid: 7,
    envelope: {
      from: [{ name: 'Alice', mailbox: 'alice', host: 'example.com', email: 'alice@example.com' }],
      to: [{ name: 'Bob', mailbox: 'bob', host: 'example.org', email: 'bob@example.org' }],
      subject: 'Plan',
      date: '2026-11-28T09:30:00Z',
    },
    flags: ['\\Seen', '\\Draft'],
    size: 1200,
    snippet: 'Hi Bob',
    hasAttachments: false,
    madeBy,
  }
}

function renderRow(message: MessageSummary) {
  const props: MessageRowProps = {
    rowKey: 'Drafts:7',
    message,
    rowFolder: 'Drafts',
    showsReadState: false,
    folderLabel: undefined,
    isSelected: false,
    isChecked: false,
    selectionSize: 0,
    isActive: true,
    onToggleSelected: vi.fn(),
    registerButton: vi.fn(),
    onFocusRow: vi.fn(),
    onKeyDown: vi.fn(),
    onSelectMessage: vi.fn(),
    actions: [],
    selectionActions: [],
    onOpenMenu: vi.fn(),
    showsRecipients: true,
  }
  return render(
    <ul>
      <MessageRow {...props} />
    </ul>,
  )
}

const PLAIN_COMPOSE: PreferencesValue = {
  preferences: { composeFormat: 'plain' },
  setPreference: () => {},
  resetLayout: () => {},
  setFolderOrder: () => {},
  setNotifyFolders: () => {},
}

function AppProviders({ children }: { children: ReactNode }) {
  return (
    <MemoryRouter initialEntries={['/']}>
      <PreferencesContext.Provider value={PLAIN_COMPOSE}>
        <NotifyProvider>{children}</NotifyProvider>
      </PreferencesContext.Provider>
    </MemoryRouter>
  )
}

function renderDraft(madeBy: MadeBy | null) {
  return render(
    <ComposeView
      accountId="test"
      fromAddress="alice@example.com"
      onClose={vi.fn()}
      initialValues={{
        to: 'bob@example.org',
        subject: 'Plan',
        body: 'Hi Bob',
        draft: { uid: 7, folder: 'Drafts', kept: [], madeBy },
      }}
    />,
    { wrapper: AppProviders },
  )
}

describe('the draft marker', () => {
  beforeEach(() => {
    vi.mocked(useSendMessage).mockReturnValue({
      status: 'idle',
      result: null,
      error: null,
      send: vi.fn(),
      reset: vi.fn(),
    } satisfies UseSendMessageResult)
  })

  describe('on a list row', () => {
    it('names the connection that wrote the draft', () => {
      renderRow(draftRow(CLAUDE))

      expect(within(screen.getByRole('listitem')).getByText('Draft by Claude')).toBeInTheDocument()
    })

    it('keeps a long name whole for assistive tech, cutting it only on screen', () => {
      const name = 'Research assistant for the quarterly planning team'
      renderRow(draftRow({ connectionId: 'c9', name }))

      const tag = screen.getByText(`Draft by ${name}`)
      expect(tag).toHaveAttribute('title', `Draft by ${name}`)
      expect(tag).toHaveClass('truncate')
      // The row's accessible name carries it too.
      expect(screen.getByRole('button', { name: new RegExp(`Draft by ${name}`) })).toBeInTheDocument()
    })

    it.each([
      ['null', null],
      ['absent', undefined],
    ])('shows nothing when madeBy is %s', (_, madeBy) => {
      renderRow(draftRow(madeBy))

      expect(screen.getByText('Plan')).toBeInTheDocument()
      expect(screen.queryByText(/^Draft by/)).not.toBeInTheDocument()
    })
  })

  describe('in compose', () => {
    it('shows it beside the title of an opened draft an assistant wrote', () => {
      renderDraft(CLAUDE)

      const title = screen.getByRole('heading', { level: 2 })
      expect(title.parentElement).toHaveTextContent('Draft by Claude')
    })

    it('shows nothing on a draft a person wrote', () => {
      renderDraft(null)

      expect(screen.queryByText(/^Draft by/)).not.toBeInTheDocument()
    })
  })

  describe('opening a draft', () => {
    function structure(madeBy: MadeBy | null | undefined): MessageStructure {
      return {
        headers: { to: 'bob@example.org', subject: 'Plan' },
        size: 200,
        text: '1',
        parts: [{ path: '1', type: 'text/plain', charset: 'utf-8', size: 6, role: 'text' }],
        madeBy,
      }
    }

    beforeEach(() => {
      vi.mocked(fetchMessagePart).mockReset()
      vi.mocked(fetchMessagePart).mockResolvedValue({
        bytes: new TextEncoder().encode('Hi Bob'),
        contentType: 'text/plain; charset=utf-8',
      })
    })

    it('carries madeBy from the open draft into compose', async () => {
      vi.mocked(fetchStructure).mockResolvedValue(structure(CLAUDE))

      const values = await loadDraft('acct-1', 'Drafts', 7, 1)

      expect(values.draft?.madeBy).toEqual(CLAUDE)
    })

    it('reads a draft without madeBy as written by a person', async () => {
      vi.mocked(fetchStructure).mockResolvedValue(structure(undefined))

      const values = await loadDraft('acct-1', 'Drafts', 7, 1)

      expect(values.draft?.madeBy).toBeNull()
    })
  })
})
