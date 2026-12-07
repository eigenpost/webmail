/** Shared fixtures for the MessageView test files: a fake server for a message's structure and
 * parts, and the render helpers. Each file declares its own `vi.mock` calls. */
import { render as rtlRender, screen, waitFor, within, type RenderOptions } from '@testing-library/react'
import type { ReactElement, ReactNode } from 'react'
import { expect, vi } from 'vitest'
import { NotifyProvider } from '@eigenpost/ui/components/notice-host'
import { TrustedSendersProvider } from '@/context/trusted-senders-provider'
import type { Folder, MessagePart, MessageStructureHeaders, SpecialFolders } from '@eigenpost/api/types'

/** `children` in the bottom-message slot and the trusted senders, as the app has them. */
function inApp(children: ReactNode): ReactElement {
  return (
    <NotifyProvider>
      <TrustedSendersProvider>{children}</TrustedSendersProvider>
    </NotifyProvider>
  )
}

/** Renders inside the app's providers; a given `wrapper` goes around them. */
export function render(ui: ReactElement, options: RenderOptions = {}) {
  const Outer = options.wrapper
  const wrapper = ({ children }: { children: ReactNode }) => (Outer ? <Outer>{inApp(children)}</Outer> : inApp(children))
  return rtlRender(ui, { ...options, wrapper })
}

/** The bottom message: the one notice with a Dismiss button. */
export function bottomMessage(role: 'alert' | 'status'): HTMLElement {
  const found = screen
    .getAllByRole(role)
    .filter((element) => within(element).queryByRole('button', { name: 'Dismiss' }) !== null)
  expect(found).toHaveLength(1)
  return found[0]
}

export function findBottomMessage(role: 'alert' | 'status'): Promise<HTMLElement> {
  return waitFor(() => bottomMessage(role))
}

/** The pane bar's toolbar: what acts on the message. */
export function paneToolbar(): HTMLElement {
  return within(document.querySelector('[data-pane-toolbar]') as HTMLElement).getByRole('toolbar')
}

/** The More on the pane bar, or on the message's own header. */
export function moreButton(where: 'bar' | 'message'): HTMLElement {
  return within(where === 'bar' ? paneToolbar() : screen.getByRole('article')).getByRole('button', { name: 'More' })
}

export const bothSpecialFolders: SpecialFolders = { trash: 'Trash', archive: 'Archive' }

export function folder(name: string): Folder {
  return { name, delimiter: '/', attributes: [], uidValidity: 1, exists: 0, unseen: 0, uidNext: 1 }
}

export const allFolders: Folder[] = [folder('INBOX'), folder('Trash'), folder('Receipts')]

export const BASE = `${import.meta.env.VITE_API_BASE_URL}/api/v1/accounts/test/folders`

export function jsonErrorResponse(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  })
}

// --- A fake server for `structure` and `parts/{path}`.

export type Content = string | Uint8Array<ArrayBuffer>

/** A part as the structure lists it, plus what `parts/{path}` serves for it. */
export interface FakePart extends MessagePart {
  content?: Content
  /** `parts/{path}` answers with this error status instead. */
  status?: number
}

export interface FakeMessage {
  headers?: MessageStructureHeaders
  text?: string
  html?: string
  parts: FakePart[]
  /** What `parts/-` serves. */
  raw?: string
  /** The folder's UIDVALIDITY: a request naming another one gets 409. */
  uidValidity?: number
}

function bytesOf(content: Content): Uint8Array<ArrayBuffer> {
  return typeof content === 'string' ? new TextEncoder().encode(content) : content
}

export function textPart(path: string, content: Content, extra: Partial<FakePart> = {}): FakePart {
  return {
    path,
    type: 'text/plain',
    charset: 'utf-8',
    size: bytesOf(content).length,
    role: 'text',
    content,
    ...extra,
  }
}

export function htmlPart(path: string, content: Content, extra: Partial<FakePart> = {}): FakePart {
  return textPart(path, content, { type: 'text/html', role: 'html', ...extra })
}

export function attachment(path: string, type: string, filename: string | undefined, content: Content = 'x'): FakePart {
  return { path, type, size: bytesOf(content).length, role: 'attachment', filename, content }
}

export function inlineImage(path: string, contentId: string, extra: Partial<FakePart> = {}): FakePart {
  return { path, type: 'image/png', size: 4, contentId, role: 'inline', content: new Uint8Array([137, 80, 78, 71]), ...extra }
}

/** A text-only message with `body` as part 1. */
export function textMessage(body: string, headers: MessageStructureHeaders = {}, more: FakePart[] = []): FakeMessage {
  return { headers, text: '1', parts: [textPart('1', body), ...more] }
}

/** An HTML-only message with `html` as part 1. */
export function htmlMessage(html: Content, more: FakePart[] = [], headers: MessageStructureHeaders = {}): FakeMessage {
  return { headers, html: '1', parts: [htmlPart('1', html), ...more] }
}

/** `messages/{uid}/structure` or `messages/{uid}/parts/{path}`, without the query. */
function routeOf(url: string): { uid: number; path: string; uidValidity: number | undefined } {
  const match = /\/messages\/(\d+)\/([^?]+)(?:\?uidValidity=(\d+))?$/.exec(url)
  if (match === null) throw new Error(`unexpected request ${url}`)
  return { uid: Number(match[1]), path: match[2], uidValidity: match[3] === undefined ? undefined : Number(match[3]) }
}

export function answer(message: FakeMessage | undefined, path: string, uidValidity: number | undefined): Response {
  if (message === undefined) return jsonErrorResponse(404, { error: 'not_found', message: 'no such message' })
  if (message.uidValidity !== undefined && uidValidity !== message.uidValidity) {
    return jsonErrorResponse(409, { error: 'uid_validity_changed', message: 'folder changed; reload' })
  }
  if (path === 'structure') {
    const parts = message.parts.map((part) => {
      const listed: MessagePart & { content?: Content; status?: number } = { ...part }
      delete listed.content
      delete listed.status
      return listed
    })
    const body = { headers: message.headers ?? {}, size: 1000, text: message.text, html: message.html, parts }
    return new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } })
  }
  if (path === 'parts/-') {
    return new Response(message.raw ?? 'Subject: raw\r\n\r\nraw body', {
      status: 200,
      headers: { 'Content-Type': 'message/rfc822' },
    })
  }
  const part = message.parts.find((candidate) => `parts/${candidate.path}` === path)
  if (part === undefined) return jsonErrorResponse(404, { error: 'not_found', message: 'no such part' })
  if (part.status !== undefined) return jsonErrorResponse(part.status, { error: 'internal', message: 'failed' })
  const contentType = part.charset ? `${part.type}; charset=${part.charset}` : part.type
  return new Response(bytesOf(part.content ?? ''), { status: 200, headers: { 'Content-Type': contentType } })
}

/** Serves `messages` (one message for every UID, or one per UID) through `fetch`.
 * `before` runs before each answer, e.g. to hold it. */
export function serve(messages: FakeMessage | Record<number, FakeMessage>, before?: (path: string) => Promise<void>) {
  vi.mocked(fetch).mockImplementation(async (input) => {
    const { uid, path, uidValidity } = routeOf(String(input))
    await before?.(path)
    const message = 'parts' in messages ? (messages as FakeMessage) : (messages as Record<number, FakeMessage>)[uid]
    return answer(message, path, uidValidity)
  })
}

/** The paths requested so far (`structure`, `parts/1`, …), in order. */
export function requested(): string[] {
  return vi.mocked(fetch).mock.calls.map(([input]) => routeOf(String(input)).path)
}

export async function frameDocument(): Promise<Document> {
  const iframe = await screen.findByTitle('Message content')
  return new DOMParser().parseFromString(iframe.getAttribute('srcdoc') ?? '', 'text/html')
}

export async function srcDoc(): Promise<string> {
  const iframe = await screen.findByTitle('Message content')
  return iframe.getAttribute('srcdoc') ?? ''
}

export function windows1252(text: string): Uint8Array<ArrayBuffer> {
  const map: Record<string, number> = { '—': 0x97, '€': 0x80, '“': 0x93, '”': 0x94 }
  return new Uint8Array([...text].map((char) => map[char] ?? char.charCodeAt(0)))
}

/** `URL.createObjectURL`/`revokeObjectURL` stubs (jsdom has neither), recording blobs. */
export function stubObjectUrls() {
  const original = { create: URL.createObjectURL, revoke: URL.revokeObjectURL }
  const blobs: Blob[] = []
  URL.createObjectURL = vi.fn((blob: Blob) => {
    blobs.push(blob)
    return `blob:http://localhost/${blobs.length}`
  })
  URL.revokeObjectURL = vi.fn()
  return {
    blobs,
    restore() {
      URL.createObjectURL = original.create
      URL.revokeObjectURL = original.revoke
    },
  }
}

/** A tab `window.open` returns: records where it was pointed. */
export function stubWindowOpen() {
  const tab = { opener: {} as unknown, location: { href: '' }, close: vi.fn() }
  const open = vi.spyOn(window, 'open').mockReturnValue(tab as unknown as Window)
  return { tab, open }
}
