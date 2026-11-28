/** A mail frame in dark mode is recoloured before it is shown, so its white page never flashes. */
import { act, renderHook, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { useMailColours } from '@/hooks/use-mail-colours'
import { ADAPTED } from '@/lib/mail-colours'

const theme = { background: 'oklch(0.145 0 0)', foreground: 'oklch(0.985 0 0)' }

const frames: HTMLIFrameElement[] = []

afterEach(() => {
  for (const frame of frames.splice(0)) frame.remove()
  vi.restoreAllMocks()
})

function emptyFrame(): HTMLIFrameElement {
  const frame = document.createElement('iframe')
  document.body.appendChild(frame)
  frames.push(frame)
  return frame
}

/** What the browser does with `srcdoc`, which jsdom doesn't load: the mail's own document. */
function loadMail(frame: HTMLIFrameElement, html: string) {
  const doc = frame.contentDocument!
  doc.open()
  doc.write(html)
  doc.close()
  Object.defineProperty(doc, 'URL', { configurable: true, get: () => 'about:srcdoc' })
}

describe('useMailColours', () => {
  it('keeps the frame hidden until the mail is recoloured, then shows it', async () => {
    const frame = emptyFrame()
    const { result } = renderHook(() => useMailColours({ current: frame }, '<p>doc</p>', theme))
    // The frame's first, empty document isn't the mail: nothing to show yet.
    expect(result.current).toBe(false)

    act(() => loadMail(frame, '<p style="color:#000">Hi</p>'))
    await waitFor(() => expect(result.current).toBe(true))
    expect(frame.contentDocument!.documentElement.hasAttribute(ADAPTED)).toBe(true)
  })

  it('shows mail at once when there is nothing to recolour', () => {
    const frame = emptyFrame()
    const { result } = renderHook(() => useMailColours({ current: frame }, '<p>doc</p>', null))
    expect(result.current).toBe(true)
    expect(frame.contentDocument!.documentElement.hasAttribute(ADAPTED)).toBe(false)
  })

  it('hides it again for a new mail until that one is recoloured', async () => {
    const frame = emptyFrame()
    const { result, rerender } = renderHook(({ srcDoc }) => useMailColours({ current: frame }, srcDoc, theme), {
      initialProps: { srcDoc: 'first' },
    })
    act(() => loadMail(frame, '<p>First</p>'))
    await waitFor(() => expect(result.current).toBe(true))

    // A new mail: the browser replaces the frame's document, unrecoloured, without the srcdoc URL yet.
    Object.defineProperty(frame.contentDocument!, 'URL', { configurable: true, get: () => 'about:blank' })
    rerender({ srcDoc: 'second' })
    expect(result.current).toBe(false)
  })

  it('shows the mail in its own colours when recolouring fails, rather than not at all', async () => {
    const colours = await import('@/lib/mail-colours')
    vi.spyOn(colours, 'adaptMailColours').mockImplementation(() => {
      throw new Error('unreadable')
    })
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
    const frame = emptyFrame()
    const { result } = renderHook(() => useMailColours({ current: frame }, '<p>doc</p>', theme))
    act(() => loadMail(frame, '<p>Hi</p>'))
    await waitFor(() => expect(result.current).toBe(true))
    expect(warn).toHaveBeenCalled()
  })
})
