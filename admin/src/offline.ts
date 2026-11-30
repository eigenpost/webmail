/**
 * "Offline" while the browser has no network, for a control's disabled reason; undefined otherwise.
 * The admin app keeps nothing to work on offline, so the browser's own signal is enough.
 */
import { useSyncExternalStore } from 'react'
import { useT } from '@/i18n'

function subscribe(onChange: () => void): () => void {
  window.addEventListener('online', onChange)
  window.addEventListener('offline', onChange)
  return () => {
    window.removeEventListener('online', onChange)
    window.removeEventListener('offline', onChange)
  }
}

export function useOfflineReason(): string | undefined {
  const t = useT()
  const online = useSyncExternalStore(subscribe, () => navigator.onLine)
  return online ? undefined : t('notices.unavailable.offline')
}
