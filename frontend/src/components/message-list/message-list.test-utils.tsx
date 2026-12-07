/** Shared fixtures and render helpers for the MessageList test files. Each file still declares its
 * own `vi.mock` calls: a mock only applies to the file that declares it. */
import { act, render as rtlRender, screen, fireEvent, type RenderOptions } from '@testing-library/react'
import { cloneElement, isValidElement, type ComponentProps, type ReactElement, type ReactNode, type Ref } from 'react'
import { vi } from 'vitest'
import { MessageList, type MessageListHandle } from '@/components/message-list'
import { NotifyProvider } from '@eigenpost/ui/components/notice-host'
import { MemoryRouter } from 'react-router'
import type { UseMessagesResult } from '@/hooks/use-messages'
import type { Folder, MessageSummary, SpecialFolders } from '@eigenpost/api/types'

/** `children` in the app's router (the search lives in the URL) and its bottom-message slot. */
function inApp(children: ReactNode): ReactElement {
  return (
    <MemoryRouter>
      <NotifyProvider>{children}</NotifyProvider>
    </MemoryRouter>
  )
}

/** The rendered list's handle, for the E # U X shortcuts, which `App.tsx` runs through
 * it. */
let listHandle: MessageListHandle | null = null

/** The handle of the list rendered last. */
export function currentListHandle(): MessageListHandle | null {
  return listHandle
}

/** `ui` with the list's handle also kept in `listHandle` (alongside the test's own ref). */
function withHandle(ui: ReactElement): ReactElement {
  if (!isValidElement(ui) || ui.type !== MessageList) return ui
  const own = (ui.props as { ref?: Ref<MessageListHandle> }).ref
  return cloneElement(ui as ReactElement<{ ref?: Ref<MessageListHandle> }>, {
    ref: (handle: MessageListHandle | null) => {
      if (handle !== null) listHandle = handle
      if (typeof own === 'function') own(handle)
      else if (own) own.current = handle
    },
  })
}

/** Renders inside the app's bottom-message slot, where the list reports results. A given
 * `wrapper` goes around the app's providers. */
export function render(ui: ReactElement, options: RenderOptions = {}) {
  const Outer = options.wrapper
  const wrapper = ({ children }: { children: ReactNode }) => (Outer ? <Outer>{inApp(children)}</Outer> : inApp(children))
  const result = rtlRender(withHandle(ui), { ...options, wrapper })
  return { ...result, rerender: (next: ReactElement) => result.rerender(withHandle(next)) }
}

export const SHORTCUT_ACTIONS = { e: 'archive', '#': 'delete', u: 'toggleRead', x: 'toggleSelect', '!': 'spam' } as const

/** Presses E, #, U or X on the focused row: the global shortcut's call into the list. */
export function pressShortcut(row: HTMLElement, key: keyof typeof SHORTCUT_ACTIONS) {
  row.focus()
  act(() => {
    listHandle?.rowAction(SHORTCUT_ACTIONS[key])
  })
}

/** A mocked `useMessages` result; `dataFor` defaults to the request it was called with. */
export type MockResult = Omit<UseMessagesResult, 'dataFor'> & Partial<Pick<UseMessagesResult, 'dataFor'>>

export function makeResult(overrides: Partial<UseMessagesResult>): MockResult {
  return {
    data: null,
    uidValidity: 7,
    error: null,
    loading: false,
    refetch: vi.fn(),
    ...overrides,
  }
}

export function summary(uid: number, subject: string, seen: boolean): MessageSummary {
  return {
    uid,
    envelope: {
      from: [{ name: '', mailbox: 'a', host: 'example.com', email: 'a@example.com' }],
      to: [{ name: '', mailbox: 'b', host: 'example.com', email: 'b@example.com' }],
      subject,
      date: '2026-07-24T10:00:00Z',
    },
    flags: seen ? ['\\Seen'] : [],
    size: 100,
    snippet: '',
    hasAttachments: false,
  }
}

export const page1: MessageSummary[] = [summary(10, 'Newest', true), summary(9, 'Middle', false)]
export const page2: MessageSummary[] = [summary(8, 'Oldest', true)]

// A full 50-message page (PAGE_SIZE) so the "has more" heuristic (page length ==
// PAGE_SIZE means there may be another page) keeps "Load more" visible for the
// pagination tests below — page1 above is intentionally short and used only by tests
// that don't care about Load more's visibility.
export const fullPage: MessageSummary[] = [
  summary(60, 'Newest', true),
  ...Array.from({ length: 48 }, (_, i) => summary(59 - i, `Filler ${i}`, true)),
  summary(9, 'Middle', false),
]

export const bothSpecialFolders: SpecialFolders = { trash: 'Trash', archive: 'Archive' }

// message-list.tsx replaced the "Load more" button with an IntersectionObserver-
// triggered sentinel (jsdom has no real IntersectionObserver implementation) — this
// fake captures every instance the component constructs (it re-observes on every
// render, by design — see the component's own comment) so tests can simulate the
// sentinel scrolling into view via `triggerLoadMoreIntersection()` below.
export class FakeIntersectionObserver {
  static instances: FakeIntersectionObserver[] = []
  callback: IntersectionObserverCallback
  root: Element | Document | null
  constructor(callback: IntersectionObserverCallback, options?: IntersectionObserverInit) {
    this.callback = callback
    this.root = options?.root ?? null
    FakeIntersectionObserver.instances.push(this)
  }
  observe = vi.fn()
  unobserve = vi.fn()
  disconnect = vi.fn()
  takeRecords = vi.fn(() => [])
  rootMargin = ''
  thresholds: number[] = []
}

/** With nothing ticked the list header has no actions: a single message
 * is acted on from its own row. Presses `key` ("e", "#", "u") on the open row. */
export function pressOnOpenRow(key: keyof typeof SHORTCUT_ACTIONS) {
  const row = document.querySelector<HTMLElement>('button[aria-current="true"]')
  if (!row) throw new Error('no open row')
  pressShortcut(row, key)
}

/** Select all lives in the selection bar: tick the first row, then select all. */
export function selectAllVisible() {
  fireEvent.click(screen.getAllByRole('checkbox', { name: /^Select message from / })[0])
  fireEvent.click(screen.getByRole('checkbox', { name: 'Select all visible messages' }))
}

export function triggerLoadMoreIntersection() {
  const observer = FakeIntersectionObserver.instances[FakeIntersectionObserver.instances.length - 1]
  act(() => {
    observer.callback(
      [{ isIntersecting: true } as IntersectionObserverEntry],
      observer as unknown as IntersectionObserver,
    )
  })
}

// The "mail design pass" rows: three folders to move to, both special folders.
export const designFolders: Folder[] = [
  { name: 'INBOX', delimiter: '/', attributes: [], uidValidity: 1, exists: 0, unseen: 0, uidNext: 1 },
  { name: 'Archive', delimiter: '/', attributes: [], uidValidity: 1, exists: 0, unseen: 0, uidNext: 1 },
  { name: 'Projects', delimiter: '/', attributes: [], uidValidity: 1, exists: 0, unseen: 0, uidNext: 1 },
]

export function renderDesignList(props: Partial<ComponentProps<typeof MessageList>> = {}) {
  return render(
    <MessageList
      accountId="test"
      folder="INBOX"
      selectedKey={null}
      onSelectMessage={vi.fn()}
      specialFolders={bothSpecialFolders}
      folders={designFolders}
      {...props}
    />,
  )
}

/** The row's open button, found by its subject. */
export function rowButton(subject: string): HTMLButtonElement {
  const button = screen.getByText(subject).closest('button')
  if (button === null) throw new Error(`no row for ${subject}`)
  return button
}

export const rowBox = (subject: string) =>
  screen.getByRole('checkbox', { name: `Select message from a@example.com: ${subject}` })

/** The highlighted card around a row's avatar and text. */
export function rowCard(subject: string): HTMLElement {
  const card = rowBox(subject).parentElement
  if (card === null) throw new Error(`no card for ${subject}`)
  return card
}

export function touchDown(element: HTMLElement, clientX = 10, clientY = 10) {
  fireEvent.pointerDown(element, { pointerType: 'touch', isPrimary: true, clientX, clientY })
}

/** A finger's tap: down, up, then the click it makes (`detail` 1, unlike a key). */
export function tap(element: HTMLElement) {
  touchDown(element)
  fireEvent.pointerUp(element, { pointerType: 'touch', isPrimary: true })
  fireEvent.click(element, { detail: 1 })
}

/** Types `value` into the search box and runs its debounce out on fake time, so the search
 * goes out without the test waiting the debounce for real. */
export async function searchFor(value: string) {
  vi.useFakeTimers()
  try {
    fireEvent.change(screen.getByRole('searchbox', { name: /search mail/i }), { target: { value } })
    await act(async () => {
      await vi.advanceTimersByTimeAsync(300)
    })
  } finally {
    vi.useRealTimers()
  }
}
