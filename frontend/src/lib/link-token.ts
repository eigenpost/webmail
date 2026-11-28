/**
 * Emailed links carry their token after `#`, which browsers never send to a server, so it
 * stays out of every proxy's log. The first read takes it out of the address bar, so it doesn't
 * sit in history or show in a screenshot, and keeps it here: the screen may be rebuilt, for
 * example when opening the link signs someone out, and must still find it.
 */
let kept: { path: string; token: string } | null = null

export function takeLinkToken(): string | null {
  const fromHash = new URLSearchParams(window.location.hash.slice(1)).get('token')
  if (fromHash) {
    kept = { path: window.location.pathname, token: fromHash }
    window.history.replaceState(window.history.state, '', window.location.pathname + window.location.search)
  }
  return kept !== null && kept.path === window.location.pathname ? kept.token : null
}
