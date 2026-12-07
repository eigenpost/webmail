import { useEffect, useRef } from 'react'

/** Leaving with unsaved changes asks first: closing the tab, and following a link inside the app. */
export function useLeaveGuard(dirty: boolean, onLink: (to: string) => void) {
  const onLinkRef = useRef(onLink)
  useEffect(() => {
    onLinkRef.current = onLink
  })
  useEffect(() => {
    if (!dirty) return
    function beforeUnload(event: BeforeUnloadEvent) {
      event.preventDefault()
    }
    function click(event: MouseEvent) {
      if (event.defaultPrevented || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return
      const anchor = event.target instanceof Element ? event.target.closest('a[href]') : null
      if (!(anchor instanceof HTMLAnchorElement) || anchor.target === '_blank' || anchor.hasAttribute('download')) return
      const url = new URL(anchor.href)
      if (url.origin !== window.location.origin) return
      if (url.pathname === window.location.pathname && url.search === window.location.search) return
      // Caught before the router sees it; the dialog follows the link if asked to.
      event.preventDefault()
      event.stopPropagation()
      onLinkRef.current(url.pathname + url.search + url.hash)
    }
    window.addEventListener('beforeunload', beforeUnload)
    document.addEventListener('click', click, true)
    return () => {
      window.removeEventListener('beforeunload', beforeUnload)
      document.removeEventListener('click', click, true)
    }
  }, [dirty])
}
