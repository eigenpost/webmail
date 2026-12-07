/** Compose's Send and archive: a reply from a conversation, sent, then the conversation archived. */
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import type { ReactNode } from 'react'
import { MemoryRouter } from 'react-router'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { ComposeView, type ComposeInitialValues, type ComposeViewProps } from '@/components/compose-view'
import { NotifyProvider } from '@eigenpost/ui/components/notice-host'
import { PreferencesContext, type PreferencesValue } from '@/context/preferences-context'
import type { UseSendMessageResult } from '@/hooks/use-send-message'
import type { SendMessageResponse } from '@eigenpost/api/types'

vi.mock('@/hooks/use-send-message', () => ({ useSendMessage: vi.fn() }))
vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return { ...actual, saveDraft: vi.fn(), bulkMessageAction: vi.fn(), ensureSpecialFolder: vi.fn() }
})

import { useSendMessage } from '@/hooks/use-send-message'
import { bulkMessageAction, ensureSpecialFolder } from '@/lib/api'

const PLAIN_COMPOSE: PreferencesValue = {
  preferences: { composeFormat: 'plain' },
  setPreference: () => {},
  resetLayout: () => {},
  setFolderOrder: () => {},
  setNotifyFolders: () => {},
}

function Providers({ children }: { children: ReactNode }) {
  return (
    <MemoryRouter>
      <PreferencesContext.Provider value={PLAIN_COMPOSE}>
        <NotifyProvider>{children}</NotifyProvider>
      </PreferencesContext.Provider>
    </MemoryRouter>
  )
}

const conversation = {
  accountId: 'test',
  folder: 'INBOX',
  members: [
    { folder: 'INBOX', uid: 1, uidValidity: 7 },
    { folder: 'Sent', uid: 4, uidValidity: 3 },
    { folder: 'INBOX', uid: 3, uidValidity: 7 },
  ],
}

const reply: ComposeInitialValues = {
  to: 'bob@example.com',
  subject: 'Re: Plan',
  body: '',
  conversation,
}

const SENT: SendMessageResponse = { accepted: ['bob@example.com'], rejected: {}, messageId: '<1@example.com>', sentCopy: 'saved', draftRemoved: null }

function result(overrides: Partial<UseSendMessageResult>): UseSendMessageResult {
  return { status: 'idle', result: null, error: null, send: vi.fn(), reset: vi.fn(), ...overrides }
}

/** Compose opened with `initialValues`; `sent()` turns the send in flight into a full send. */
function renderCompose(props: Partial<ComposeViewProps> = {}) {
  const send = vi.fn()
  vi.mocked(useSendMessage).mockReturnValue(result({ send }))
  const element = (extra: Partial<ComposeViewProps> = {}) => (
    <ComposeView accountId="test" fromAddress="alice@example.com" onClose={vi.fn()} {...props} {...extra} />
  )
  const { rerender } = render(element(), { wrapper: Providers })
  return {
    send,
    sent: () => {
      vi.mocked(useSendMessage).mockReturnValue(result({ status: 'sent', result: { ...SENT }, send }))
      rerender(element())
    },
  }
}

function pressSend(shiftKey: boolean) {
  fireEvent.keyDown(screen.getByLabelText('Message'), { key: 'Enter', ctrlKey: true, shiftKey })
}

beforeEach(() => {
  vi.mocked(bulkMessageAction).mockReset()
  vi.mocked(ensureSpecialFolder).mockReset().mockResolvedValue('Archive')
})

describe('Send and archive', () => {
  it('Ctrl+Shift+Enter sends, then moves the members in the folder read to Archive, with Undo', async () => {
    vi.mocked(bulkMessageAction)
      .mockResolvedValueOnce({
        results: [
          { folder: 'INBOX', uid: 1, error: null, newUid: 40, uidValidity: 9 },
          { folder: 'INBOX', uid: 3, error: null, newUid: 41, uidValidity: 9 },
        ],
      })
      .mockResolvedValueOnce({ results: [{ folder: 'Archive', uid: 40, error: null }, { folder: 'Archive', uid: 41, error: null }] })
    const onArchived = vi.fn()
    const onArchiveUndone = vi.fn()
    const { send, sent } = renderCompose({ initialValues: reply, onArchived, onArchiveUndone })

    pressSend(true)
    expect(send).toHaveBeenCalledTimes(1)
    expect(bulkMessageAction).not.toHaveBeenCalled()
    sent()

    expect(await screen.findByText('Sent and archived')).toBeInTheDocument()
    expect(screen.queryByText('Sent')).not.toBeInTheDocument()
    expect(bulkMessageAction).toHaveBeenCalledWith('test', {
      action: 'move',
      targets: [
        { folder: 'INBOX', uid: 1, uidValidity: 7 },
        { folder: 'INBOX', uid: 3, uidValidity: 7 },
      ],
      destFolder: 'Archive',
    })
    expect(onArchived).toHaveBeenCalledWith(['INBOX:1', 'Sent:4', 'INBOX:3'])

    fireEvent.click(screen.getByRole('button', { name: 'Undo' }))

    await waitFor(() => expect(onArchiveUndone).toHaveBeenCalledTimes(1))
    expect(bulkMessageAction).toHaveBeenLastCalledWith('test', {
      action: 'move',
      targets: [
        { folder: 'Archive', uid: 40, uidValidity: 9 },
        { folder: 'Archive', uid: 41, uidValidity: 9 },
      ],
      destFolder: 'INBOX',
    })
  })

  it('says Sent, but not archived when the move fails', async () => {
    vi.mocked(bulkMessageAction).mockResolvedValueOnce({
      results: [
        { folder: 'INBOX', uid: 1, error: null, newUid: 40, uidValidity: 9 },
        { folder: 'INBOX', uid: 3, error: 'Refused by the mail server', newUid: null },
      ],
    })
    const onArchived = vi.fn()
    const { sent } = renderCompose({ initialValues: reply, onArchived })

    pressSend(true)
    sent()

    expect(await screen.findByText('Sent, but not archived: Refused by the mail server')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Undo' })).not.toBeInTheDocument()
    expect(onArchived).not.toHaveBeenCalled()
  })

  it('Ctrl+Enter alone is a plain Send', async () => {
    const { send, sent } = renderCompose({ initialValues: reply })

    pressSend(false)
    expect(send).toHaveBeenCalledTimes(1)
    sent()

    expect(await screen.findByText('Sent')).toBeInTheDocument()
    expect(bulkMessageAction).not.toHaveBeenCalled()
    expect(ensureSpecialFolder).not.toHaveBeenCalled()
  })

  it('outside a conversation, Ctrl+Shift+Enter sends nothing and the menu has no Send and archive', () => {
    const { send } = renderCompose({ initialValues: { ...reply, conversation: undefined } })

    pressSend(true)
    expect(send).not.toHaveBeenCalled()
    expect(screen.getByRole('button', { name: 'Schedule' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Send options' })).not.toBeInTheDocument()
  })
})
