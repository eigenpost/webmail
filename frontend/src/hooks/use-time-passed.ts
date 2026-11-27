/**
 * Whether the instant `at` (RFC 3339) has passed, turning true when it does without anything else
 * re-rendering. `undefined` or an unparseable time is never passed.
 */
import { useEffect, useState } from 'react'

// setTimeout fires at once past about 24.8 days, so a later time waits in steps of this.
const LONGEST_WAIT_MS = 2 ** 31 - 1

export function useTimePassed(at: string | undefined): boolean {
  const time = at === undefined ? Number.NaN : new Date(at).getTime()
  const [passedAt, setPassedAt] = useState<number | null>(null)
  const passed = !Number.isNaN(time) && (passedAt === time || time <= Date.now())

  useEffect(() => {
    if (Number.isNaN(time) || time <= Date.now()) return
    let timer = 0
    const wait = () => {
      const left = time - Date.now()
      if (left <= 0) {
        setPassedAt(time)
        return
      }
      timer = window.setTimeout(wait, Math.min(left, LONGEST_WAIT_MS))
    }
    wait()
    return () => window.clearTimeout(timer)
  }, [time])

  return passed
}
