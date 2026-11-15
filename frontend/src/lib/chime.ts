/**
 * The new-mail sound: two short rising tones made with Web Audio, so there is no file to host
 * or load. Never throws: a browser without Web Audio, or one that won't play before the person
 * has used the page, just stays silent.
 */

declare global {
  interface Window {
    webkitAudioContext?: typeof AudioContext
  }
}

let context: AudioContext | null = null

function audioContext(): AudioContext | null {
  if (context) return context
  const Context = typeof window === 'undefined' ? undefined : (window.AudioContext ?? window.webkitAudioContext)
  if (!Context) return null
  context = new Context()
  return context
}

/** One tone at `frequency`, starting `start` seconds from now, fading out over `length`. */
function tone(audio: AudioContext, frequency: number, start: number, length: number) {
  const at = audio.currentTime + start
  const oscillator = audio.createOscillator()
  const gain = audio.createGain()
  oscillator.type = 'sine'
  oscillator.frequency.value = frequency
  gain.gain.setValueAtTime(0.0001, at)
  gain.gain.exponentialRampToValueAtTime(0.2, at + 0.01)
  gain.gain.exponentialRampToValueAtTime(0.0001, at + length)
  oscillator.connect(gain)
  gain.connect(audio.destination)
  oscillator.start(at)
  oscillator.stop(at + length + 0.02)
}

export function playChime(): void {
  try {
    const audio = audioContext()
    if (!audio) return
    const play = () => {
      try {
        tone(audio, 880, 0, 0.18)
        tone(audio, 1318.5, 0.14, 0.26)
      } catch (err) {
        console.warn('New-mail sound failed', err)
      }
    }
    if (audio.state === 'suspended') {
      audio.resume().then(play, (err: unknown) => console.warn('New-mail sound not allowed yet', err))
      return
    }
    play()
  } catch (err) {
    console.warn('New-mail sound failed', err)
  }
}
