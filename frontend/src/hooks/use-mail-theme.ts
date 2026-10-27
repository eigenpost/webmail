/**
 * The app's colours for HTML mail that sets none of its own, in dark mode (specs/022
 * research R6); `null` in light mode, where mail keeps its white page. The mail frame is
 * sandboxed and can't read the app's CSS variables, so their values are passed in.
 */
import { useMemo } from 'react'
import { useTheme } from '@/hooks/use-theme'
import type { MailTheme } from '@/lib/sanitize-mail'

export function useMailTheme(): MailTheme | null {
  const { resolvedTheme } = useTheme()
  return useMemo(() => {
    if (resolvedTheme !== 'dark' || typeof document === 'undefined') return null
    const style = getComputedStyle(document.documentElement)
    const background = style.getPropertyValue('--background').trim()
    const foreground = style.getPropertyValue('--foreground').trim()
    if (background === '' || foreground === '') return null
    return { background, foreground }
  }, [resolvedTheme])
}
