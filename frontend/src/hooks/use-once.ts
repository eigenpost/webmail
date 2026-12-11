import { useEffect, useRef } from 'react'

/** Runs `run` once on mount; a grant or an enrollment token works once, and React may start an effect twice in development. */
export function useOnce(run: () => void) {
  const first = useRef<(() => void) | null>(run)
  useEffect(() => {
    const pending = first.current
    first.current = null
    pending?.()
  }, [])
}
