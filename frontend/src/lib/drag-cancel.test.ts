/** The ways out of a drag whose normal end (dragend, pointerup) got swallowed. */
import { afterEach, describe, expect, it, vi } from 'vitest'
import { whileDragging } from '@/lib/drag-cancel'

let stops: (() => void)[] = []

/** Starts a drag and remembers its stop, so a failing test can't leave listeners for the next. */
function drag(options?: { native?: boolean }) {
  const cancel = vi.fn()
  const stop = whileDragging(cancel, options)
  stops.push(stop)
  return { cancel, stop }
}

function key(name: string): KeyboardEvent {
  const event = new KeyboardEvent('keydown', { key: name, bubbles: true, cancelable: true })
  window.dispatchEvent(event)
  return event
}

function setVisibility(state: DocumentVisibilityState) {
  vi.spyOn(document, 'visibilityState', 'get').mockReturnValue(state)
  document.dispatchEvent(new Event('visibilitychange'))
}

afterEach(() => {
  for (const stop of stops) stop()
  stops = []
  vi.restoreAllMocks()
})

const exits: [string, () => void][] = [
  ['Escape', () => key('Escape')],
  ['window blur', () => window.dispatchEvent(new Event('blur'))],
  ['the page hidden', () => setVisibility('hidden')],
  ['pointercancel', () => window.dispatchEvent(new Event('pointercancel'))],
  ['lostpointercapture', () => window.dispatchEvent(new Event('lostpointercapture'))],
]

describe('whileDragging', () => {
  it.each(exits)('%s cancels the drag exactly once', (_name, fire) => {
    const { cancel } = drag()
    fire()
    fire()
    // Every other exit after the first must not cancel again either.
    for (const [, other] of exits) other()
    expect(cancel).toHaveBeenCalledTimes(1)
  })

  it.each(['Enter', 'Esc', 'a', 'Tab'])('the key %j does not cancel', (name) => {
    const { cancel } = drag()
    key(name)
    expect(cancel).not.toHaveBeenCalled()
  })

  it('the page becoming visible does not cancel', () => {
    const { cancel } = drag()
    setVisibility('visible')
    expect(cancel).not.toHaveBeenCalled()
  })

  describe('a native drag', () => {
    // The browser cancels the pointer as a native drag starts; that must not end it.
    it.each(['pointercancel', 'lostpointercapture'])('ignores %s', (type) => {
      const { cancel } = drag({ native: true })
      window.dispatchEvent(new Event(type))
      expect(cancel).not.toHaveBeenCalled()
    })

    it.each(exits.slice(0, 3))('still cancels on %s', (_name, fire) => {
      const { cancel } = drag({ native: true })
      fire()
      expect(cancel).toHaveBeenCalledTimes(1)
    })
  })

  it('stop() removes every listener without cancelling, and can be called again', () => {
    const { cancel, stop } = drag()
    stop()
    stop()
    for (const [, fire] of exits) fire()
    expect(cancel).not.toHaveBeenCalled()
  })

  it('a second drag ends the first one’s listeners without cancelling it', () => {
    const first = drag()
    const second = drag()
    expect(first.cancel).not.toHaveBeenCalled()
    key('Escape')
    expect(first.cancel).not.toHaveBeenCalled()
    expect(second.cancel).toHaveBeenCalledTimes(1)
  })

  it('stopping an earlier drag leaves the current one watched', () => {
    const first = drag()
    const second = drag()
    first.stop()
    key('Escape')
    expect(second.cancel).toHaveBeenCalledTimes(1)
  })

  it('takes Escape from other listeners only while a drag is live', () => {
    const seen = vi.fn()
    const { stop } = drag()
    // Added after the drag started, so only the drag's capture-phase stop can hide Esc from it.
    window.addEventListener('keydown', seen)
    try {
      const during = key('Escape')
      expect(seen).not.toHaveBeenCalled()
      expect(during.defaultPrevented).toBe(true)

      stop()
      const after = key('Escape')
      expect(seen).toHaveBeenCalledTimes(1)
      expect(after.defaultPrevented).toBe(false)

      // The drag that Esc cancelled has let go of the key as well.
      drag()
      key('Escape')
      expect(seen).toHaveBeenCalledTimes(1)
      key('Escape')
      expect(seen).toHaveBeenCalledTimes(2)
    } finally {
      window.removeEventListener('keydown', seen)
    }
  })
})
