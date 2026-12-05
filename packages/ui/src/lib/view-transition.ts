import { flushSync } from "react-dom"

/**
 * Runs a layout change (a sidebar or panel opening) as a view transition: the browser snapshots
 * the page before and after and slides between the two on the compositor. Animating the panes'
 * widths instead re-renders the mail screen on every frame; this changes the layout once.
 * Without the API, or with less motion asked for, the change happens at once.
 */
export function withViewTransition(update: () => void): void {
  if (!viewTransitionsWanted()) {
    update()
    return
  }
  // React must have written the new layout before the browser takes its "after" snapshot.
  document.startViewTransition(() => flushSync(update))
}

/** Whether a change should run as a view transition: the browser has the API and less motion
 * isn't asked for. For navigations, pass it as the router's `viewTransition`. */
export function viewTransitionsWanted(): boolean {
  const lessMotion =
    document.documentElement.dataset.motion === "always" ||
    window.matchMedia("(prefers-reduced-motion: reduce)").matches
  return !lessMotion && typeof document.startViewTransition === "function"
}
