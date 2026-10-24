/** The cookie `components/ui/sidebar.tsx` writes on every toggle. The primitive only
 * writes it (shadcn expects a server to read it back), so the client reads it here. */
const SIDEBAR_COOKIE_NAME = 'sidebar_state'

/** Same breakpoint as `useLayoutMode`'s desktop. */
const DESKTOP_QUERY = '(min-width: 1024px)'

/** The remembered sidebar state: the person's last choice if the cookie exists,
 * otherwise expanded on desktop widths and collapsed below (spec 019 R17). */
export function sidebarOpenFromCookie(): boolean {
  const prefix = `${SIDEBAR_COOKIE_NAME}=`
  const cookie = document.cookie
    .split(';')
    .map((part) => part.trim())
    .find((part) => part.startsWith(prefix))
  if (cookie !== undefined) return cookie === `${prefix}true`
  return typeof window.matchMedia === 'function' && window.matchMedia(DESKTOP_QUERY).matches
}
