// A drag's state is normally cleared by `dragend` or `pointerup`, but those can
// be swallowed: a screenshot shortcut, an app switch or the browser taking the
// pointer away leaves the app thinking a drag is still in progress. While a
// drag is live these listeners give it other ways out, all of which call the
// drag's own cancel.

let endActive: (() => void) | null = null

/**
 * Watches for the ways a drag can be abandoned and calls `cancel` once on the
 * first of them. Call the returned function when the drag ends normally; it
 * removes the listeners without cancelling. Starting another drag ends the
 * previous one's listeners without cancelling it.
 */
export function whileDragging(cancel: () => void, options: { native?: boolean } = {}): () => void {
  endActive?.()
  // A native (HTML) drag starts with the browser cancelling the pointer, as the pointer
  // events standard says it must; listening for that would end every such drag at once.
  // Native drags only get the focus and visibility exits, plus Esc.
  const watchPointer = options.native !== true

  let live = true

  const stop = () => {
    if (!live) return
    live = false
    window.removeEventListener('keydown', onKeyDown, true)
    window.removeEventListener('blur', onAbandon)
    document.removeEventListener('visibilitychange', onVisibilityChange)
    if (watchPointer) {
      window.removeEventListener('pointercancel', onAbandon, true)
      window.removeEventListener('lostpointercapture', onAbandon, true)
    }
    if (endActive === stop) endActive = null
  }

  const onAbandon = () => {
    if (!live) return
    stop()
    cancel()
  }

  // Capture phase so the drag sees Esc before a menu or dialog does. The key
  // is only taken while a drag is live; otherwise they keep their own Esc.
  function onKeyDown(event: KeyboardEvent) {
    if (event.key !== 'Escape') return
    event.stopPropagation()
    event.preventDefault()
    onAbandon()
  }

  function onVisibilityChange() {
    if (document.visibilityState === 'hidden') onAbandon()
  }

  window.addEventListener('keydown', onKeyDown, true)
  window.addEventListener('blur', onAbandon)
  document.addEventListener('visibilitychange', onVisibilityChange)
  if (watchPointer) {
    window.addEventListener('pointercancel', onAbandon, true)
    window.addEventListener('lostpointercapture', onAbandon, true)
  }

  endActive = stop
  return stop
}
