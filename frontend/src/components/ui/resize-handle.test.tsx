/** `ResizeHandle` (specs/020 R5, contracts/ui.md "Resize handles"): the WAI-ARIA window splitter. */
import { act, fireEvent, render, screen } from '@testing-library/react'
import { useState } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ResizeHandle } from '@/components/ui/resize-handle'

const GUARD_CLASS = '[&_iframe]:pointer-events-none'

/** A pane width held in state, as the app holds it. */
function Harness({
  initial = 256,
  onChange,
  onCommit,
  side,
}: {
  initial?: number
  onChange: (px: number) => void
  onCommit: (px: number) => void
  side?: 'start' | 'end'
}) {
  const [width, setWidth] = useState(initial)
  return (
    <ResizeHandle
      aria-label="Resize folders"
      value={width}
      min={192}
      max={320}
      defaultValue={256}
      side={side}
      onChange={(px) => {
        setWidth(px)
        onChange(px)
      }}
      onCommit={onCommit}
    />
  )
}

function setup(props: { initial?: number; side?: 'start' | 'end' } = {}) {
  const onChange = vi.fn()
  const onCommit = vi.fn()
  render(<Harness {...props} onChange={onChange} onCommit={onCommit} />)
  return { handle: screen.getByRole('separator', { name: 'Resize folders' }), onChange, onCommit }
}

// jsdom has no pointer capture; a small stand-in for the three methods the handle uses.
const captured = new Set<number>()
const pointerCapture = {
  setPointerCapture: (id: number) => void captured.add(id),
  releasePointerCapture: (id: number) => void captured.delete(id),
  hasPointerCapture: (id: number) => captured.has(id),
}

beforeEach(() => {
  captured.clear()
  for (const [name, value] of Object.entries(pointerCapture)) {
    Object.defineProperty(Element.prototype, name, { value, configurable: true, writable: true })
  }
})

afterEach(() => {
  for (const name of Object.keys(pointerCapture)) Reflect.deleteProperty(Element.prototype, name)
  vi.useRealTimers()
  vi.restoreAllMocks()
  document.body.className = ''
  document.body.style.cursor = ''
  document.body.style.userSelect = ''
})

describe('ResizeHandle semantics', () => {
  it('is a focusable vertical separator with its values', () => {
    const { handle } = setup({ initial: 300 })
    expect(handle).toHaveAttribute('aria-orientation', 'vertical')
    expect(handle).toHaveAttribute('aria-valuenow', '300')
    expect(handle).toHaveAttribute('aria-valuemin', '192')
    expect(handle).toHaveAttribute('aria-valuemax', '320')
    expect(handle).toHaveAttribute('tabindex', '0')
  })
})

describe('ResizeHandle keys', () => {
  beforeEach(() => vi.useFakeTimers())

  it('steps 16 px, 64 px with Shift, and follows aria-valuenow', () => {
    const { handle, onChange } = setup()
    fireEvent.keyDown(handle, { key: 'ArrowRight' })
    expect(onChange).toHaveBeenLastCalledWith(272)
    expect(handle).toHaveAttribute('aria-valuenow', '272')
    fireEvent.keyDown(handle, { key: 'ArrowLeft', shiftKey: true })
    expect(onChange).toHaveBeenLastCalledWith(208)
    expect(handle).toHaveAttribute('aria-valuenow', '208')
  })

  it('goes to min and max with Home and End', () => {
    const { handle, onChange } = setup()
    fireEvent.keyDown(handle, { key: 'End' })
    expect(onChange).toHaveBeenLastCalledWith(320)
    fireEvent.keyDown(handle, { key: 'Home' })
    expect(onChange).toHaveBeenLastCalledWith(192)
  })

  it('resets to the default with Enter', () => {
    const { handle, onChange, onCommit } = setup({ initial: 300 })
    fireEvent.keyDown(handle, { key: 'Enter' })
    expect(onChange).toHaveBeenLastCalledWith(256)
    act(() => {
      vi.advanceTimersByTime(400)
    })
    expect(onCommit).toHaveBeenCalledExactlyOnceWith(256)
  })

  it('clamps to the bounds', () => {
    const { handle, onChange } = setup({ initial: 312 })
    fireEvent.keyDown(handle, { key: 'ArrowRight', shiftKey: true })
    expect(onChange).toHaveBeenLastCalledWith(320)
    onChange.mockClear()
    fireEvent.keyDown(handle, { key: 'ArrowRight' })
    expect(onChange).not.toHaveBeenCalled()
  })

  it('grows leftwards on the start side', () => {
    const { handle, onChange } = setup({ side: 'start' })
    fireEvent.keyDown(handle, { key: 'ArrowLeft' })
    expect(onChange).toHaveBeenLastCalledWith(272)
  })

  it('commits once per run of keys, after they stop', () => {
    const { handle, onCommit } = setup()
    fireEvent.keyDown(handle, { key: 'ArrowRight' })
    act(() => {
      vi.advanceTimersByTime(300)
    })
    fireEvent.keyDown(handle, { key: 'ArrowRight' })
    act(() => {
      vi.advanceTimersByTime(300)
    })
    fireEvent.keyDown(handle, { key: 'ArrowRight' })
    expect(onCommit).not.toHaveBeenCalled()

    act(() => {
      vi.advanceTimersByTime(400)
    })
    expect(onCommit).toHaveBeenCalledExactlyOnceWith(304)
  })

  it('commits a pending run on blur', () => {
    const { handle, onCommit } = setup()
    fireEvent.keyDown(handle, { key: 'ArrowLeft' })
    fireEvent.blur(handle)
    expect(onCommit).toHaveBeenCalledExactlyOnceWith(240)
    act(() => {
      vi.advanceTimersByTime(1000)
    })
    expect(onCommit).toHaveBeenCalledTimes(1)
  })

  it('commits nothing for a key that changes nothing', () => {
    const { handle, onCommit } = setup()
    fireEvent.keyDown(handle, { key: 'Enter' })
    fireEvent.keyDown(handle, { key: 'a' })
    act(() => {
      vi.advanceTimersByTime(1000)
    })
    expect(onCommit).not.toHaveBeenCalled()
  })

  it('ignores keys with a modifier', () => {
    const { handle, onChange } = setup()
    fireEvent.keyDown(handle, { key: 'ArrowRight', ctrlKey: true })
    expect(onChange).not.toHaveBeenCalled()
  })
})

describe('ResizeHandle drag', () => {
  it('resizes while dragging and commits once on release', () => {
    const { handle, onChange, onCommit } = setup()
    fireEvent.pointerDown(handle, { pointerId: 1, button: 0, clientX: 100 })
    expect(document.body).toHaveClass(GUARD_CLASS)
    expect(handle).toHaveAttribute('data-dragging')

    fireEvent.pointerMove(handle, { pointerId: 1, clientX: 130 })
    fireEvent.pointerMove(handle, { pointerId: 1, clientX: 140 })
    expect(onChange).toHaveBeenLastCalledWith(296)
    expect(onCommit).not.toHaveBeenCalled()

    fireEvent.pointerUp(handle, { pointerId: 1, clientX: 140 })
    expect(onCommit).toHaveBeenCalledExactlyOnceWith(296)
    expect(document.body).not.toHaveClass(GUARD_CLASS)
    expect(handle).not.toHaveAttribute('data-dragging')
  })

  it('clamps a drag to the bounds', () => {
    const { handle, onChange, onCommit } = setup()
    fireEvent.pointerDown(handle, { pointerId: 1, button: 0, clientX: 100 })
    fireEvent.pointerMove(handle, { pointerId: 1, clientX: 900 })
    expect(onChange).toHaveBeenLastCalledWith(320)
    fireEvent.pointerMove(handle, { pointerId: 1, clientX: -900 })
    expect(onChange).toHaveBeenLastCalledWith(192)
    fireEvent.pointerUp(handle, { pointerId: 1 })
    expect(onCommit).toHaveBeenCalledExactlyOnceWith(192)
  })

  it('commits nothing for a click without movement', () => {
    const { handle, onCommit } = setup()
    fireEvent.pointerDown(handle, { pointerId: 1, button: 0, clientX: 100 })
    fireEvent.pointerUp(handle, { pointerId: 1, clientX: 100 })
    expect(onCommit).not.toHaveBeenCalled()
  })

  it('puts the width back and removes the guard when cancelled', () => {
    const { handle, onChange, onCommit } = setup()
    fireEvent.pointerDown(handle, { pointerId: 1, button: 0, clientX: 100 })
    fireEvent.pointerMove(handle, { pointerId: 1, clientX: 150 })
    fireEvent.pointerCancel(handle, { pointerId: 1 })

    expect(onChange).toHaveBeenLastCalledWith(256)
    expect(onCommit).not.toHaveBeenCalled()
    expect(document.body).not.toHaveClass(GUARD_CLASS)
  })

  it('ignores a button other than the main one', () => {
    const { handle } = setup()
    fireEvent.pointerDown(handle, { pointerId: 1, button: 2, clientX: 100 })
    expect(document.body).not.toHaveClass(GUARD_CLASS)
  })

  it('resets to the default on double-click and commits it', () => {
    const { handle, onChange, onCommit } = setup({ initial: 300 })
    fireEvent.doubleClick(handle)
    expect(onChange).toHaveBeenCalledExactlyOnceWith(256)
    expect(onCommit).toHaveBeenCalledExactlyOnceWith(256)
  })
})
