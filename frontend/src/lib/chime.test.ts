/** The new-mail sound: two tones, never an error. */
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

class FakeParam {
  value = 0
  setValueAtTime() {}
  exponentialRampToValueAtTime() {}
}

let contexts: FakeAudioContext[] = []

class FakeAudioContext {
  state: AudioContextState = 'running'
  currentTime = 0
  destination = {}
  frequencies: number[] = []
  resume = vi.fn(() => {
    this.state = 'running'
    return Promise.resolve()
  })
  constructor() {
    contexts.push(this)
  }
  createOscillator() {
    const oscillator = {
      type: 'sine',
      frequency: new FakeParam(),
      connect: () => {},
      start: () => {
        this.frequencies.push(oscillator.frequency.value)
      },
      stop: () => {},
    }
    return oscillator
  }
  createGain() {
    return { gain: new FakeParam(), connect: () => {} }
  }
}

/** A fresh module each time: it keeps its one AudioContext. */
async function loadChime() {
  vi.resetModules()
  return (await import('@/lib/chime')).playChime
}

describe('playChime', () => {
  beforeEach(() => {
    contexts = []
  })

  afterEach(() => {
    vi.unstubAllGlobals()
    vi.restoreAllMocks()
  })

  it('plays two rising tones on one context', async () => {
    vi.stubGlobal('AudioContext', FakeAudioContext)
    const playChime = await loadChime()
    playChime()
    playChime()
    expect(contexts).toHaveLength(1)
    expect(contexts[0].frequencies).toEqual([880, 1318.5, 880, 1318.5])
  })

  it('resumes a suspended context first', async () => {
    vi.stubGlobal('AudioContext', FakeAudioContext)
    const playChime = await loadChime()
    playChime()
    contexts[0].frequencies = []
    contexts[0].state = 'suspended'
    playChime()
    expect(contexts[0].frequencies).toEqual([])
    await vi.waitFor(() => expect(contexts[0].frequencies).toEqual([880, 1318.5]))
    expect(contexts[0].resume).toHaveBeenCalledTimes(1)
  })

  it('stays silent without Web Audio', async () => {
    vi.stubGlobal('AudioContext', undefined)
    const playChime = await loadChime()
    expect(() => playChime()).not.toThrow()
  })

  it('stays silent when the context throws', async () => {
    vi.stubGlobal(
      'AudioContext',
      class {
        constructor() {
          throw new Error('not allowed')
        }
      },
    )
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
    const playChime = await loadChime()
    expect(() => playChime()).not.toThrow()
    expect(warn).toHaveBeenCalled()
  })
})
