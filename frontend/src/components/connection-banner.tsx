import { useConnection } from '@/context/connection-context'

/** Fixed over the top of the screen; takes no space and renders nothing when hidden. */
export function ConnectionBanner() {
  const { banner } = useConnection()
  if (banner === null) return null
  return (
    <div
      role="status"
      aria-live="polite"
      className="fixed inset-x-0 top-0 z-40 bg-destructive px-4 py-1.5 text-center text-sm font-medium text-background"
    >
      {banner}
    </div>
  )
}
