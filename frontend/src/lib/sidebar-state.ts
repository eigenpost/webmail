/** The cookie `components/ui/sidebar.tsx` writes on every toggle. The primitive only
 * writes it (shadcn expects a server to read it back), so the client reads it here. */
const SIDEBAR_COOKIE_NAME = 'sidebar_state'

/** The remembered sidebar state: expanded only if the person last left it expanded. */
export function sidebarOpenFromCookie(): boolean {
  return document.cookie.split(';').some((part) => part.trim() === `${SIDEBAR_COOKIE_NAME}=true`)
}
