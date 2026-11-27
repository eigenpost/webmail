/**
 * Recolours a mail frame's document for the dark theme as soon as it is parsed, and says when it
 * may be shown: until then the frame would flash the mail's white page. The frame needs
 * `allow-same-origin` (never scripts) for the app to reach its document.
 */
import { useEffect, useState, type RefObject } from 'react'
import { adaptMailColours } from '@/lib/mail-colours'
import type { MailTheme } from '@/lib/sanitize-mail'

export function useMailColours(
  frameRef: RefObject<HTMLIFrameElement | null>,
  srcDoc: string,
  adapt: MailTheme | null,
): boolean {
  // The document recoloured last; shown once it is the current one.
  const [doneFor, setDoneFor] = useState<string | null>(null)

  useEffect(() => {
    const frame = frameRef.current
    if (adapt === null || !frame) return
    let raf = 0
    let finished = false
    const finish = () => {
      if (finished) return
      finished = true
      cancelAnimationFrame(raf)
      setDoneFor(srcDoc)
    }
    const tryAdapt = () => {
      const doc = frame.contentDocument
      // The frame's first, empty document comes before the mail's.
      if (!doc || doc.URL !== 'about:srcdoc' || doc.readyState === 'loading' || doc.body === null) return false
      try {
        adaptMailColours(doc, adapt)
      } catch (error) {
        // The mail shows in its own colours rather than not at all.
        console.warn('Could not recolour the mail for the dark theme', error)
      }
      finish()
      return true
    }
    // As soon as it is parsed, without waiting for its images as `load` does.
    const poll = () => {
      if (!tryAdapt()) raf = requestAnimationFrame(poll)
    }
    const onLoad = () => {
      tryAdapt()
    }
    frame.addEventListener('load', onLoad)
    poll()
    return () => {
      cancelAnimationFrame(raf)
      frame.removeEventListener('load', onLoad)
    }
  }, [frameRef, srcDoc, adapt])

  return adapt === null || doneFor === srcDoc
}
