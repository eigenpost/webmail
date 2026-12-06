import { createElement, type ReactNode } from 'react'
import { fireEvent, renderHook } from '@testing-library/react'
import { afterEach, describe, expect, it, vi, type Mock } from 'vitest'
import { PreferencesContext, type PreferencesValue } from '@/context/preferences-context'
import { useGlobalShortcuts, type GlobalShortcutHandlers } from '@/hooks/use-global-shortcuts'
import type { Preferences } from '@/lib/preferences'

type Handlers = Record<keyof GlobalShortcutHandlers, Mock>

function handlers(): Handlers {
  return {
    onCompose: vi.fn(),
    onComposeInNewWindow: vi.fn(),
    onReply: vi.fn(),
    onReplyAll: vi.fn(),
    onForward: vi.fn(),
    onArchive: vi.fn(),
    onDelete: vi.fn(),
    onToggleRead: vi.fn(),
    onToggleSelect: vi.fn(),
    onSpam: vi.fn(),
    onToggleMute: vi.fn(),
    onUndo: vi.fn(),
    onFocusSearch: vi.fn(),
    onOpenFilters: vi.fn(),
    onShowShortcuts: vi.fn(),
    onNextMessage: vi.fn(),
    onPreviousMessage: vi.fn(),
    onNextInConversation: vi.fn(),
    onPreviousInConversation: vi.fn(),
    onToggleMessage: vi.fn(),
    onToggleSheet: vi.fn(),
    onEscape: vi.fn(),
  }
}

function mount(h: GlobalShortcutHandlers, preferences: Preferences = {}) {
  const value: PreferencesValue = { preferences, setPreference: vi.fn(), resetLayout: vi.fn(), setFolderOrder: vi.fn(), setNotifyFolders: vi.fn() }
  const wrapper = ({ children }: { children: ReactNode }) => createElement(PreferencesContext, { value }, children)
  return renderHook(() => useGlobalShortcuts(h), { wrapper })
}

/** Appends `element` to the body for the test; removed in `afterEach`. */
function add<T extends HTMLElement>(element: T): T {
  document.body.append(element)
  return element
}

function element(html: string): HTMLElement {
  const holder = document.createElement('div')
  holder.innerHTML = html
  return add(holder.firstElementChild as HTMLElement)
}

afterEach(() => {
  document.body.innerHTML = ''
})

/** Every handler that ran, by name. */
function called(h: Handlers): string[] {
  return Object.entries(h)
    .filter(([, fn]) => fn.mock.calls.length > 0)
    .map(([name]) => name)
}

describe('useGlobalShortcuts', () => {
  it('! is typed with Shift on most layouts and still runs onSpam', () => {
    const h = handlers()
    mount(h)

    fireEvent.keyDown(document.body, { key: '!', shiftKey: true })

    expect(called(h)).toEqual(['onSpam'])
  })

  it('! does nothing while typing in a field', () => {
    const h = handlers()
    mount(h)

    fireEvent.keyDown(element('<input />'), { key: '!', shiftKey: true })

    expect(called(h)).toEqual([])
  })

  it.each([
    ['c', 'onCompose'],
    ['r', 'onReply'],
    ['a', 'onReplyAll'],
    ['f', 'onForward'],
    ['e', 'onArchive'],
    ['#', 'onDelete'],
    ['u', 'onToggleRead'],
    ['x', 'onToggleSelect'],
    ['!', 'onSpam'],
    ['m', 'onToggleMute'],
    ['z', 'onUndo'],
    ['/', 'onFocusSearch'],
  ])('%s runs %s once and nothing else', (key, name) => {
    const h = handlers()
    mount(h)

    const event = new KeyboardEvent('keydown', { key, bubbles: true, cancelable: true })
    document.body.dispatchEvent(event)

    expect(called(h)).toEqual([name])
    expect(event.defaultPrevented).toBe(true)
  })

  it('Shift + F opens the filters', () => {
    const h = handlers()
    mount(h)

    fireEvent.keyDown(document.body, { key: 'F', shiftKey: true })

    expect(called(h)).toEqual(['onOpenFilters'])
  })

  it('F without Shift (Caps Lock) does nothing', () => {
    const h = handlers()
    mount(h)

    fireEvent.keyDown(document.body, { key: 'F' })

    expect(called(h)).toEqual([])
  })

  it('J and K step next and previous, saying whether the key is held', () => {
    const h = handlers()
    mount(h)

    fireEvent.keyDown(document.body, { key: 'j' })
    fireEvent.keyDown(document.body, { key: 'j', repeat: true })
    fireEvent.keyDown(document.body, { key: 'k' })
    fireEvent.keyDown(document.body, { key: 'k', repeat: true })

    expect(h.onNextMessage.mock.calls).toEqual([[false], [true]])
    expect(h.onPreviousMessage.mock.calls).toEqual([[false], [true]])
  })

  it('other keys act once per press, not while repeating', () => {
    const h = handlers()
    mount(h)

    fireEvent.keyDown(document.body, { key: 'e' })
    fireEvent.keyDown(document.body, { key: 'e', repeat: true })
    fireEvent.keyDown(document.body, { key: 'e', repeat: true })

    expect(h.onArchive).toHaveBeenCalledTimes(1)
  })

  it('Shift + / by the physical key opens the list', () => {
    const h = handlers()
    mount(h)

    fireEvent.keyDown(document.body, { key: '?', code: 'Slash', shiftKey: true })

    expect(called(h)).toEqual(['onShowShortcuts'])
  })

  it('"?" elsewhere on the layout also opens the list', () => {
    const h = handlers()
    mount(h)

    fireEvent.keyDown(document.body, { key: '?', code: 'Minus', shiftKey: true })

    expect(called(h)).toEqual(['onShowShortcuts'])
  })

  it('"/" typed with Shift (its key on some layouts) searches', () => {
    const h = handlers()
    mount(h)

    fireEvent.keyDown(document.body, { key: '/', code: 'Digit7', shiftKey: true })

    expect(called(h)).toEqual(['onFocusSearch'])
  })

  it.each([
    ['Ctrl', { ctrlKey: true }],
    ['Meta', { metaKey: true }],
    ['Alt', { altKey: true }],
  ])('ignores keys with %s held', (_name, modifier) => {
    const h = handlers()
    mount(h)

    for (const key of ['c', 'r', 'e', 'j', '/', 'z']) fireEvent.keyDown(document.body, { key, ...modifier })
    fireEvent.keyDown(document.body, { key: '?', code: 'Slash', shiftKey: true, ...modifier })

    expect(called(h)).toEqual([])
  })

  it.each([
    ['an input', '<input aria-label="field">'],
    ['a text area', '<textarea aria-label="field"></textarea>'],
    ['a select', '<select aria-label="field"><option>a</option></select>'],
    ['contenteditable', '<div contenteditable="true" tabindex="0">text</div>'],
    ['a textbox role', '<div role="textbox" tabindex="0"></div>'],
  ])('ignores keys typed in %s', (_name, html) => {
    const h = handlers()
    mount(h)
    const field = element(html)

    for (const key of ['c', 'j', '/', 'e', 'z']) fireEvent.keyDown(field, { key })

    expect(called(h)).toEqual([])
  })

  it('a contenteditable="false" region is not a field', () => {
    const h = handlers()
    mount(h)
    const region = element('<div contenteditable="false" tabindex="0"></div>')

    fireEvent.keyDown(region, { key: 'c' })

    expect(h.onCompose).toHaveBeenCalledTimes(1)
  })

  it.each(['dialog', 'alertdialog', 'menu', 'listbox'])('ignores keys while a %s is open', (role) => {
    const h = handlers()
    mount(h)
    element(`<div role="${role}"></div>`)

    for (const key of ['c', 'j', '/', 'e']) fireEvent.keyDown(document.body, { key })
    fireEvent.keyDown(document.body, { key: 'Escape' })

    expect(called(h)).toEqual([])
  })

  it.each([
    ['closing', 'data-closed=""'],
    ['ending', 'data-ending-style=""'],
    ['hidden', 'hidden'],
  ])('a %s menu no longer takes the key', (_name, attribute) => {
    const h = handlers()
    mount(h)
    element(`<div role="menu" ${attribute}></div>`)

    fireEvent.keyDown(document.body, { key: 'c' })

    expect(h.onCompose).toHaveBeenCalledTimes(1)
  })

  it('a key something else already handled is left alone', () => {
    const h = handlers()
    mount(h)
    const row = element('<button type="button">row</button>')
    row.addEventListener('keydown', (event) => event.preventDefault())

    fireEvent.keyDown(row, { key: 'e' })
    fireEvent.keyDown(row, { key: 'Escape' })

    expect(called(h)).toEqual([])
  })

  it('an action left undefined does nothing and keeps the key', () => {
    const h = handlers()
    mount({ ...h, onReply: undefined })

    const event = new KeyboardEvent('keydown', { key: 'r', bubbles: true, cancelable: true })
    document.body.dispatchEvent(event)

    expect(called(h)).toEqual([])
    expect(event.defaultPrevented).toBe(false)
  })

  describe('with the shortcuts preference off', () => {
    it('single keys do nothing', () => {
      const h = handlers()
      mount(h, { shortcuts: false })

      for (const key of ['c', 'r', 'a', 'f', 'e', '#', 'u', 'x', 'z', '/', 'j', 'k']) {
        fireEvent.keyDown(document.body, { key })
      }
      fireEvent.keyDown(document.body, { key: '?', code: 'Slash', shiftKey: true })

      expect(called(h)).toEqual([])
    })

    it('Escape still closes', () => {
      const h = handlers()
      mount(h, { shortcuts: false })

      fireEvent.keyDown(document.body, { key: 'Escape' })

      expect(called(h)).toEqual(['onEscape'])
    })
  })

  describe('Escape', () => {
    it('closes from the page', () => {
      const h = handlers()
      mount(h)

      const event = new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true })
      document.body.dispatchEvent(event)

      expect(called(h)).toEqual(['onEscape'])
      expect(event.defaultPrevented).toBe(true)
    })

    it('works while typing in compose', () => {
      const h = handlers()
      mount(h)
      const compose = element('<div data-compose=""><input aria-label="To"><textarea aria-label="Message"></textarea></div>')

      fireEvent.keyDown(compose.querySelector('textarea') as HTMLElement, { key: 'Escape' })
      fireEvent.keyDown(compose.querySelector('input') as HTMLElement, { key: 'Escape' })

      expect(h.onEscape).toHaveBeenCalledTimes(2)
    })

    it('leaves other fields alone (the search field clears itself)', () => {
      const h = handlers()
      mount(h)
      const field = element('<input aria-label="Search">')

      fireEvent.keyDown(field, { key: 'Escape' })

      expect(h.onEscape).not.toHaveBeenCalled()
    })

    it('with a modifier does nothing', () => {
      const h = handlers()
      mount(h)

      for (const modifier of [{ shiftKey: true }, { ctrlKey: true }, { metaKey: true }, { altKey: true }]) {
        fireEvent.keyDown(document.body, { key: 'Escape', ...modifier })
      }

      expect(h.onEscape).not.toHaveBeenCalled()
    })

    it('closes one layer: a dialog that closes on this Escape keeps compose open', () => {
      const h = handlers()
      mount(h)
      const dialog = element('<div role="dialog"><button type="button">Cancel</button></div>')
      // The dialog's own Escape handler removes it before the key reaches the document.
      dialog.addEventListener('keydown', (event) => {
        if (event.key === 'Escape') dialog.remove()
      })

      fireEvent.keyDown(dialog.querySelector('button') as HTMLElement, { key: 'Escape' })
      expect(h.onEscape).not.toHaveBeenCalled()

      fireEvent.keyDown(document.body, { key: 'Escape' })
      expect(h.onEscape).toHaveBeenCalledTimes(1)
    })
  })

  it('stops listening once unmounted', () => {
    const h = handlers()
    const { unmount } = mount(h)
    unmount()

    fireEvent.keyDown(document.body, { key: 'c' })
    fireEvent.keyDown(document.body, { key: 'Escape' })

    expect(called(h)).toEqual([])
  })
})
