/**
 * What the admin app needs to know about this install, loaded once for the shell: where the webmail
 * is, the mail server's version, and whether Eigenpost runs the mail server. Without one, the pages that
 * manage it show as unavailable.
 */
import { useEffect, useState, type ReactNode } from 'react'
import { getAdminApp } from '@eigenpost/api'
import type { AdminAppInfo } from '@eigenpost/api/types'
import { AppInfoContext } from '@/app-info-state'

export function AppInfoProvider({ children }: { children: ReactNode }) {
  const [info, setInfo] = useState<AdminAppInfo | undefined>(undefined)
  useEffect(() => {
    let cancelled = false
    getAdminApp()
      .then((value) => {
        // An older server leaves `bundled` out; it always ran its own mail server.
        if (!cancelled) setInfo({ ...value, bundled: value.bundled !== false })
      })
      .catch((err: unknown) => {
        console.warn('Could not load the admin app information', err)
        // Unknown: the mail pages stay open and say for themselves when there's no server.
        if (!cancelled) setInfo({ webmailUrl: null, version: null, bundled: true })
      })
    return () => {
      cancelled = true
    }
  }, [])
  return <AppInfoContext.Provider value={info}>{children}</AppInfoContext.Provider>
}
