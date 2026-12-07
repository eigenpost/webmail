import { act, cleanup, fireEvent, render as rtlRender, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ReactElement, ReactNode } from 'react'
import { MemoryRouter } from 'react-router'
import { beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import {
  ComposeView,
  type ComposeHandle,
  type ComposeInitialValues,
  type ComposeViewProps,
} from '@/components/compose-view'
import { NotifyProvider } from '@eigenpost/ui/components/notice-host'
import { PreferencesContext, type PreferencesValue } from '@/context/preferences-context'
import type { UseSendMessageResult } from '@/hooks/use-send-message'
import type { OutgoingComposeMessage } from '@/lib/api'
import type { Signature } from '@eigenpost/api/types'

vi.mock('@/hooks/use-send-message', () => ({ useSendMessage: vi.fn() }))
vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return {
    ...actual,
    saveDraft: vi.fn(),
    replaceDraft: vi.fn(),
    deleteDraft: vi.fn(),
    fetchCorrespondents: vi.fn(),
  }
})

import { useSendMessage } from '@/hooks/use-send-message'
import { deleteDraft, fetchCorrespondents, saveDraft } from '@/lib/api'

// jsdom lays nothing out; ProseMirror measures a Range to scroll the cursor into view.
function emptyRects(): DOMRectList {
  const list: DOMRect[] = []
  return Object.assign(list, { item: (index: number) => list[index] ?? null }) as unknown as DOMRectList
}
if (typeof Range.prototype.getClientRects !== 'function') {
  Range.prototype.getClientRects = emptyRects
  Range.prototype.getBoundingClientRect = () => new DOMRect()
}

// The quote's frame measures its body with a ResizeObserver; jsdom has none.
if (typeof globalThis.ResizeObserver === 'undefined') {
  globalThis.ResizeObserver = class {
    observe() {}
    unobserve() {}
    disconnect() {}
  }
}

const PNG_DATA_URL = 'data:image/png;base64,iVBORw=='

const SIGNATURES: Signature[] = [
  { id: 's-full', name: 'Full', html: '<p>Alice Example</p>', updatedAt: '2026-10-27T10:00:00Z' },
  { id: 's-short', name: 'Short', html: '<p>A.</p>', updatedAt: '2026-10-27T10:00:00Z' },
  { id: 's-logo', name: 'Logo', html: `<p>Alice <img src="${PNG_DATA_URL}" width="16"></p>`, updatedAt: '2026-10-27T10:00:00Z' },
  { id: 's-work', name: 'Work', html: '<p>Alice at Work</p>', updatedAt: '2026-10-27T10:00:00Z' },
]

const ACCOUNTS: ComposeViewProps['fromAccounts'] = [
  { id: 'acct-1', address: 'alice@example.com', newSignatureId: 's-full', replySignatureId: 's-short' },
  { id: 'acct-2', address: 'alice@example.org', newSignatureId: 's-work', replySignatureId: null },
]

function preferencesFor(composeFormat: 'rich' | 'plain'): PreferencesValue {
  return { preferences: { composeFormat }, setPreference: () => {}, resetLayout: () => {}, setFolderOrder: () => {}, setNotifyFolders: () => {} }
}

let send = vi.fn<(message: OutgoingComposeMessage) => Promise<void>>()

function makeResult(overrides: Partial<UseSendMessageResult> = {}): UseSendMessageResult {
  return { status: 'idle', result: null, error: null, send, reset: vi.fn(), ...overrides }
}

function render(ui: ReactElement, format: 'rich' | 'plain' = 'rich') {
  function Providers({ children }: { children: ReactNode }) {
    return (
      <MemoryRouter>
        <PreferencesContext.Provider value={preferencesFor(format)}>
          <NotifyProvider>{children}</NotifyProvider>
        </PreferencesContext.Provider>
      </MemoryRouter>
    )
  }
  return rtlRender(ui, { wrapper: Providers })
}

function renderCompose(props: Partial<ComposeViewProps> = {}, format: 'rich' | 'plain' = 'rich') {
  return render(
    <ComposeView accountId="acct-1" fromAddress="alice@example.com" onClose={vi.fn()} {...props} />,
    format,
  )
}

/** The editor, once its lazy chunk has resolved and rendered. */
const editor = () => screen.findByRole('textbox', { name: 'Message' })

function lastSent(): OutgoingComposeMessage {
  const call = send.mock.calls.at(-1)
  if (call === undefined) throw new Error('nothing sent')
  return call[0]
}

async function sendNow() {
  fireEvent.click(screen.getByRole('button', { name: /^send/i }))
  await waitFor(() => expect(send).toHaveBeenCalled())
  return lastSent()
}

// The editor is a lazy chunk; loading it the first time can take seconds while other suites compete
// for the CPU. Loaded here, before any test renders, the lazy import finds it ready, and a chunk that
// fails to load fails this hook instead of looking like a missing textbox.
beforeAll(async () => {
  await import('@/components/compose/rich-editor')
})

beforeEach(() => {
  send = vi.fn(() => Promise.resolve())
  vi.mocked(useSendMessage).mockReturnValue(makeResult())
  vi.mocked(saveDraft).mockReset().mockResolvedValue({ uid: 40, folder: 'Drafts', attachments: [] })
  vi.mocked(deleteDraft).mockReset().mockResolvedValue(undefined)
  vi.mocked(fetchCorrespondents).mockReset().mockResolvedValue([])
})

describe('ComposeView, formatted', () => {
  it('sends the editor’s HTML and its plain-text form', async () => {
    renderCompose({ initialValues: { to: 'bob@example.org', subject: 'Plan', body: 'Hi Bob\n\nBye' } })
    await editor()

    const message = await sendNow()

    expect(message.htmlBody).toBe('<p>Hi Bob</p><p>Bye</p>')
    expect(message.textBody).toBe('Hi Bob\n\nBye')
    expect(message.to).toEqual(['bob@example.org'])
    expect(screen.queryByRole('textbox', { name: 'Message' })?.tagName).not.toBe('TEXTAREA')
    expect(screen.getByRole('toolbar', { name: 'Formatting' })).toBeInTheDocument()
  })
})

const QUOTE_BAR = 'margin:0 0 0 .8ex;border-left:1px solid #ccc;padding-left:1ex'

function replyWithQuote(overrides: Partial<ComposeInitialValues> = {}): ComposeInitialValues {
  return {
    to: 'Bob <bob@example.org>',
    subject: 'Re: Plan',
    body: '\n\nOn Monday, Bob wrote:\n> Original',
    origin: { folder: 'INBOX', uid: 7, uidValidity: 1, action: 'reply' },
    quote: {
      html: '<html><head><style>p{color:red}</style></head><body><p style="color:blue">Original</p><img src="cid:chart@example.org"></body></html>',
      allowRemote: false,
      cidImages: new Map([['chart@example.org', PNG_DATA_URL]]),
      header: 'On Monday, Bob wrote:',
      inlineFiles: [{ file: new File(['png'], 'chart.png', { type: 'image/png' }), contentId: 'chart@example.org' }],
    },
    ...overrides,
  }
}

describe('ComposeView, the outgoing quote', () => {
  it('sends the original as blockquote.imapio-quote with the inline bar, its body only, cid kept', async () => {
    renderCompose({ initialValues: replyWithQuote() })
    await editor()

    const message = await sendNow()

    expect(message.htmlBody).toContain(
      `<p>On Monday, Bob wrote:</p><blockquote type="cite" class="imapio-quote" style="${QUOTE_BAR}"><p style="color:blue">Original</p><img src="cid:chart@example.org"></blockquote>`,
    )
    expect(message.htmlBody).not.toContain('<style>')
    expect(message.textBody).toBe('On Monday, Bob wrote:\n\n> Original')
    expect(message.attachments).toEqual([
      { filename: 'chart.png', mimeType: 'image/png', content: expect.any(File), contentId: 'chart@example.org' },
    ])
    expect(message.origin).toEqual({ folder: 'INBOX', uid: 7, uidValidity: 1, action: 'reply' })
  })

  it('Remove quote drops the quote and its pictures', async () => {
    renderCompose({ initialValues: replyWithQuote() })
    await editor()

    fireEvent.click(await screen.findByRole('button', { name: 'Remove quote' }))
    const message = await sendNow()

    expect(message.htmlBody).not.toContain('blockquote')
    expect(message.attachments).toEqual([])
  })
})

describe('ComposeView, the folded quote', () => {
  it('starts as the ••• button under the attribution line, without the frame', async () => {
    renderCompose({ initialValues: replyWithQuote() })
    await editor()

    const toggle = await screen.findByRole('button', { name: 'Show quoted text' })
    expect(toggle).toHaveTextContent('•••')
    expect(toggle).toHaveAttribute('aria-expanded', 'false')
    expect(screen.queryByTitle('Quoted message')).not.toBeInTheDocument()
    expect(screen.getByRole('textbox', { name: 'Message' })).toHaveTextContent('On Monday, Bob wrote:')
  })

  it('pressed, the frame shows the original', async () => {
    renderCompose({ initialValues: replyWithQuote() })
    await editor()

    fireEvent.click(await screen.findByRole('button', { name: 'Show quoted text' }))

    const frame = await screen.findByTitle('Quoted message')
    expect(frame.getAttribute('srcdoc')).toContain('<p style="color:blue">Original</p>')
    expect(screen.queryByRole('button', { name: 'Show quoted text' })).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Remove quote' })).toBeInTheDocument()
  })

  it('Remove works while folded', async () => {
    renderCompose({ initialValues: replyWithQuote() })
    await editor()
    await screen.findByRole('button', { name: 'Show quoted text' })

    fireEvent.click(screen.getByRole('button', { name: 'Remove quote' }))

    await waitFor(() => expect(screen.queryByRole('button', { name: 'Show quoted text' })).not.toBeInTheDocument())
    const message = await sendNow()
    expect(message.htmlBody).not.toContain('blockquote')
  })

  it('a message sent with the quote folded carries the whole quote, as one sent open does', async () => {
    renderCompose({ initialValues: replyWithQuote() })
    await editor()
    await screen.findByRole('button', { name: 'Show quoted text' })
    const folded = await sendNow()

    fireEvent.click(screen.getByRole('button', { name: 'Show quoted text' }))
    await screen.findByTitle('Quoted message')
    send.mockClear()
    const opened = await sendNow()

    expect(folded.htmlBody).toContain('<blockquote type="cite" class="imapio-quote"')
    expect(folded.htmlBody).toContain('<p style="color:blue">Original</p>')
    expect(folded.htmlBody).toBe(opened.htmlBody)
    expect(folded.textBody).toBe('On Monday, Bob wrote:\n\n> Original')
  })
})

describe('ComposeView, a plain-text original folded', () => {
  const BODY = '\n\nOn Monday, Bob wrote:\n> Line one\n> \n> Line two'
  const plainReply = (): ComposeInitialValues => ({
    to: 'Bob <bob@example.org>',
    subject: 'Re: Plan',
    body: BODY,
    origin: { folder: 'INBOX', uid: 7, uidValidity: 1, action: 'reply' },
    quote: {
      html: '',
      text: '> Line one\n> \n> Line two',
      allowRemote: false,
      cidImages: new Map(),
      header: 'On Monday, Bob wrote:',
      inlineFiles: [],
    },
  })

  it('starts as the ••• button under the attribution line, and pressed shows the text', async () => {
    renderCompose({ initialValues: plainReply() })
    await editor()

    const toggle = await screen.findByRole('button', { name: 'Show quoted text' })
    expect(screen.getByRole('textbox', { name: 'Message' })).toHaveTextContent('On Monday, Bob wrote:')
    expect(screen.queryByText(/Line one/)).not.toBeInTheDocument()

    fireEvent.click(toggle)
    expect(await screen.findByText(/Line one/)).toBeInTheDocument()
    expect(screen.queryByTitle('Quoted message')).not.toBeInTheDocument()
  })

  it('sends the whole quote, as the unfolded plain quote was sent before', async () => {
    renderCompose({ initialValues: plainReply() })
    await editor()
    await screen.findByRole('button', { name: 'Show quoted text' })
    const folded = await sendNow()
    cleanup()

    send.mockClear()
    // The same reply as formatted compose opened it before: the quote in the editor.
    renderCompose({ initialValues: { ...plainReply(), quote: undefined } })
    await editor()
    const before = await sendNow()

    // The same quote; only the empty first line to write on is new.
    expect(folded.htmlBody).toBe(`<p></p>${before.htmlBody}`)
    expect(folded.textBody).toBe(before.textBody)
    expect(before.htmlBody).toBe('<p>On Monday, Bob wrote:</p><blockquote><p>Line one</p><p>Line two</p></blockquote>')
    expect(folded.textBody).toContain('> Line one')
  })

  it('plain compose keeps the textarea with the quote as text', async () => {
    renderCompose({ initialValues: plainReply() }, 'plain')
    const body = await editor()
    expect(body.tagName).toBe('TEXTAREA')
    expect(screen.queryByRole('button', { name: 'Show quoted text' })).not.toBeInTheDocument()
    const message = await sendNow()
    expect(message.textBody).toBe(BODY)
  })
})

describe('ComposeView, signatures', () => {
  const props = (initialValues?: ComposeInitialValues): Partial<ComposeViewProps> => ({
    signatures: SIGNATURES,
    fromAccounts: ACCOUNTS,
    initialValues,
  })

  it('a new message starts with the From account’s new-message default', async () => {
    renderCompose(props({ to: 'bob@example.org' }))
    await editor()

    const message = await sendNow()

    expect(message.htmlBody).toContain('<div class="imapio-signature"><p>Alice Example</p></div>')
    expect(message.textBody).toBe('-- \nAlice Example')
  })

  it('a reply starts with the reply default, above the quote', async () => {
    renderCompose(props(replyWithQuote()))
    await editor()

    const message = await sendNow()

    expect(message.htmlBody).toMatch(/<div class="imapio-signature"><p>A\.<\/p><\/div><p>On Monday, Bob wrote:<\/p><blockquote/)
    expect(message.htmlBody).not.toContain('Alice Example')
  })

  it('the Signature menu swaps to another one, or None', async () => {
    const user = userEvent.setup()
    renderCompose(props({ to: 'bob@example.org' }))
    await editor()

    await user.click(screen.getByRole('button', { name: 'Signature' }))
    await user.click(await screen.findByRole('menuitemradio', { name: 'Short' }))
    // A radio item keeps the menu open.
    await user.keyboard('{Escape}')
    await waitFor(() => expect(screen.queryByRole('menu')).not.toBeInTheDocument())
    let message = await sendNow()
    expect(message.htmlBody).toContain('<div class="imapio-signature"><p>A.</p></div>')
    expect(message.htmlBody).not.toContain('Alice Example')

    await user.click(screen.getByRole('button', { name: 'Signature' }))
    await user.click(await screen.findByRole('menuitemradio', { name: 'None' }))
    message = await sendNow()
    expect(message.htmlBody).not.toContain('imapio-signature')
    expect(message.textBody).not.toContain('-- ')
  })

  it('changing From swaps to the new account’s default', async () => {
    const user = userEvent.setup()
    renderCompose(props({ to: 'bob@example.org' }))
    await editor()

    await user.click(screen.getByRole('combobox', { name: 'From' }))
    await user.click(await screen.findByRole('option', { name: 'alice@example.org' }))
    const message = await sendNow()

    expect(message.from).toBe('alice@example.org')
    expect(message.htmlBody).toContain('<div class="imapio-signature"><p>Alice at Work</p></div>')
    expect(message.htmlBody).not.toContain('Alice Example')
  })

  it('changing From keeps a signature the person picked', async () => {
    const user = userEvent.setup()
    renderCompose(props({ to: 'bob@example.org' }))
    await editor()

    await user.click(screen.getByRole('button', { name: 'Signature' }))
    await user.click(await screen.findByRole('menuitemradio', { name: 'Short' }))
    await user.click(screen.getByRole('combobox', { name: 'From' }))
    await user.click(await screen.findByRole('option', { name: 'alice@example.org' }))
    const message = await sendNow()

    expect(message.htmlBody).toContain('<p>A.</p>')
    expect(message.htmlBody).not.toContain('Alice at Work')
  })

  it('sends a data: picture as an inline part with a cid: reference', async () => {
    renderCompose({
      signatures: SIGNATURES,
      fromAccounts: [{ id: 'acct-1', address: 'alice@example.com', newSignatureId: 's-logo', replySignatureId: null }],
      initialValues: { to: 'bob@example.org' },
    })
    await editor()

    const message = await sendNow()

    const cid = /<img src="cid:(picture-[0-9a-f]{8}@eigenpost)"/.exec(message.htmlBody ?? '')?.[1]
    expect(cid).toBeDefined()
    expect(message.htmlBody).not.toContain('data:')
    expect(message.attachments).toEqual([
      { filename: `${cid?.replace('@eigenpost', '')}.png`, mimeType: 'image/png', content: expect.any(File), contentId: cid },
    ])
    const picture = message.attachments?.[0]?.content
    expect(picture && new Uint8Array(await picture.arrayBuffer())).toEqual(new Uint8Array([137, 80, 78, 71]))
  })
})

describe('ComposeView, keys and drafts', () => {
  it('Ctrl+Enter sends from any field', async () => {
    renderCompose({ initialValues: { to: 'bob@example.org', subject: 'Plan' } })
    await editor()

    fireEvent.keyDown(screen.getByLabelText('Subject'), { key: 'Enter', ctrlKey: true })

    await waitFor(() => expect(send).toHaveBeenCalledTimes(1))
  })

  it('an untouched compose saves nothing; an edited one saves, and Discard deletes that draft', async () => {
    const onClose = vi.fn()
    const handle: { current: ComposeHandle | null } = { current: null }
    renderCompose({ onClose, ref: handle, initialValues: { to: 'bob@example.org' } })
    await editor()

    await act(async () => {
      expect(await handle.current?.flush()).toBe(true)
    })
    expect(saveDraft).not.toHaveBeenCalled()

    fireEvent.change(screen.getByLabelText('Subject'), { target: { value: 'Plan' } })
    await act(async () => {
      expect(await handle.current?.flush()).toBe(true)
    })
    expect(saveDraft).toHaveBeenCalledTimes(1)
    expect(vi.mocked(saveDraft).mock.calls[0][1]).toMatchObject({ subject: 'Plan', to: ['bob@example.org'] })
    expect(await screen.findByRole('status')).toHaveTextContent('Saved')

    fireEvent.click(screen.getByRole('button', { name: 'Discard' }))

    await waitFor(() => expect(onClose).toHaveBeenCalledTimes(1))
    expect(deleteDraft).toHaveBeenCalledWith('acct-1', 40)
  })

  it('with onDiscard, Discard closes and hands the saved draft over for Undo instead of deleting it', async () => {
    const onClose = vi.fn()
    const onDiscard = vi.fn()
    const handle: { current: ComposeHandle | null } = { current: null }
    renderCompose({ onClose, onDiscard, ref: handle, initialValues: { to: 'bob@example.org' } })
    await editor()
    fireEvent.change(screen.getByLabelText('Subject'), { target: { value: 'Plan' } })
    await act(async () => {
      await handle.current?.flush()
    })

    fireEvent.click(screen.getByRole('button', { name: 'Discard' }))

    await waitFor(() => expect(onClose).toHaveBeenCalledTimes(1))
    expect(onDiscard).toHaveBeenCalledWith({ accountId: 'acct-1', uid: 40 })
    expect(deleteDraft).not.toHaveBeenCalled()
  })

  it('Discard with nothing saved just closes', async () => {
    const onClose = vi.fn()
    renderCompose({ onClose })
    await editor()

    fireEvent.click(screen.getByRole('button', { name: 'Discard' }))

    await waitFor(() => expect(onClose).toHaveBeenCalledTimes(1))
    expect(deleteDraft).not.toHaveBeenCalled()
  })

  it('Send names the saved draft and its kept attachments', async () => {
    const handle: { current: ComposeHandle | null } = { current: null }
    vi.mocked(saveDraft).mockResolvedValue({
      uid: 40,
      folder: 'Drafts',
      attachments: [{ path: '2', filename: 'plan.pdf', mimeType: 'application/pdf', size: 3, contentId: null }],
    })
    renderCompose({
      ref: handle,
      initialValues: { to: 'bob@example.org', attachments: [new File(['pdf'], 'plan.pdf', { type: 'application/pdf' })] },
    })
    await editor()
    fireEvent.change(screen.getByLabelText('Subject'), { target: { value: 'Plan' } })
    await act(async () => {
      await handle.current?.flush()
    })

    const message = await sendNow()

    expect(message.draftUid).toBe(40)
    expect(message.keepAttachments).toEqual(['2'])
    expect(message.attachments).toEqual([])
  })

  it('a picked suggestion is sent as a recipient', async () => {
    const user = userEvent.setup()
    vi.mocked(fetchCorrespondents).mockResolvedValue([{ name: 'Bob', address: 'bob@example.org', sent: 3, received: 1 }])
    renderCompose({ accountId: 'acct-suggest' })
    await editor()

    await user.type(screen.getByLabelText('To'), 'bo')
    await screen.findByRole('option', { name: /Bob/ })
    await user.keyboard('{Enter}')
    const message = await sendNow()

    expect(message.to).toEqual(['Bob <bob@example.org>'])
  })
})

describe('ComposeView, plain text (composeFormat: plain)', () => {
  it('is the textarea, no editor or toolbar, and sends text only', async () => {
    renderCompose({ initialValues: { to: 'bob@example.org', body: 'Hi Bob' } }, 'plain')

    const body = screen.getByLabelText('Message')
    expect(body.tagName).toBe('TEXTAREA')
    expect(screen.queryByRole('toolbar', { name: 'Formatting' })).not.toBeInTheDocument()
    const message = await sendNow()
    expect(message.textBody).toBe('Hi Bob')
    expect(message.htmlBody).toBeUndefined()
  })

  it('puts the signature after "-- ", above a reply’s quote', async () => {
    renderCompose(
      {
        signatures: SIGNATURES,
        fromAccounts: ACCOUNTS,
        initialValues: { to: 'bob@example.org', body: 'On Monday, Bob wrote:\n> hi', origin: { folder: 'INBOX', uid: 7, uidValidity: 1, action: 'reply' } },
      },
      'plain',
    )

    expect(screen.getByLabelText('Message')).toHaveValue('\n\n-- \nA.\n\nOn Monday, Bob wrote:\n> hi')
  })

  it('the Signature menu and From swap the plain signature', async () => {
    const user = userEvent.setup()
    renderCompose({ signatures: SIGNATURES, fromAccounts: ACCOUNTS }, 'plain')
    const body = screen.getByLabelText('Message')
    expect(body).toHaveValue('\n\n-- \nAlice Example')

    await user.click(screen.getByRole('combobox', { name: 'From' }))
    await user.click(await screen.findByRole('option', { name: 'alice@example.org' }))
    expect(body).toHaveValue('\n\n-- \nAlice at Work')

    await user.click(screen.getByRole('button', { name: 'Signature' }))
    await user.click(await screen.findByRole('menuitemradio', { name: 'None' }))
    expect(body).toHaveValue('\n\n')
  })

  it('an HTML original is quoted as "> " lines, with no quote node', async () => {
    renderCompose({ initialValues: replyWithQuote() }, 'plain')

    expect(screen.getByLabelText('Message')).toHaveValue('\n\nOn Monday, Bob wrote:\n> Original')
    expect(screen.queryByRole('button', { name: 'Remove quote' })).not.toBeInTheDocument()
    const message = await sendNow()
    expect(message.htmlBody).toBeUndefined()
    expect(message.attachments).toEqual([])
  })
})
