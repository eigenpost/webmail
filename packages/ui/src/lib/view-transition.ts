import { flushSync } from "react-dom"

/**
 * Runs a layout change (a sidebar or panel opening) as a view transition: the browser snapshots
 * the page before and after and slides between the two on the compositor. Animating the panes'
 * widths instead re-renders the mail screen on every frame; this changes the layout once.
 * Without the API, or with less motion asked for, the change happens at once.
 */
export function withViewTransition(
  update: () => void,
  options: { waitFor?: string; focus?: string } = {},
): void {
  const { waitFor, focus } = options
  if (!viewTransitionsWanted()) {
    update()
    if (focus !== undefined) void appeared(focus).then(() => focusOn(focus))
    return
  }
  // React must have written the new layout before the browser takes its "after" snapshot. A page
  // that renders a loading state first names, in `waitFor`, an element its real content has: the
  // snapshot waits for it, at most WAIT_MS, while the old one stays on screen.
  const transition = document.startViewTransition(async () => {
    flushSync(update)
    if (waitFor !== undefined) await appeared(waitFor)
  })
  // A second toggle while one runs skips the first: its `ready` rejects with an AbortError, which
  // is expected. Anything else (two panes sharing a name) is a bug worth seeing.
  transition.ready.catch((error: unknown) => {
    if (!(error instanceof DOMException && error.name === "AbortError")) console.error(error)
  })
  // The control that started a page change is usually gone afterwards, which leaves keyboard and
  // screen reader focus on the body; `focus` names where it goes once the new page is in place.
  if (focus !== undefined) void transition.finished.then(() => focusOn(focus))
}

function focusOn(selector: string): void {
  document.querySelector<HTMLElement>(selector)?.focus()
}

const WAIT_MS = 400

// Watches the DOM rather than polling each frame: while a transition's update runs the browser
// holds back rendering, so animation frames never come and a frame loop would stall the transition.
function appeared(selector: string): Promise<void> {
  return new Promise((resolve) => {
    if (document.querySelector(selector) !== null) {
      resolve()
      return
    }
    const done = () => {
      observer.disconnect()
      clearTimeout(timer)
      resolve()
    }
    const observer = new MutationObserver(() => {
      if (document.querySelector(selector) !== null) done()
    })
    observer.observe(document.body, { childList: true, subtree: true })
    const timer = setTimeout(done, WAIT_MS)
  })
}

/** Whether a change should run as a view transition: the browser has the API and less motion
 * isn't asked for. (The router's own `viewTransition` option needs a data router, which the
 * webmail doesn't use, so navigations go through withViewTransition too.) */
function viewTransitionsWanted(): boolean {
  const lessMotion =
    document.documentElement.dataset.motion === "always" ||
    window.matchMedia("(prefers-reduced-motion: reduce)").matches
  return !lessMotion && typeof document.startViewTransition === "function"
}
