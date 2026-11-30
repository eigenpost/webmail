/**
 * Where to go after signing in: `returnTo` when it is a path on this site, else `/`.
 * `//host` and `/\\host` start with a slash, but browsers read them as another site.
 */
export function safeReturnTo(returnTo: string | null): string {
  return returnTo !== null && /^\/(?![/\\])/.test(returnTo) ? returnTo : '/'
}
