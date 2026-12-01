/** What the shell knows about this install (`AppInfoProvider` in `app-info.tsx` loads it). */
import { createContext, useContext } from 'react'
import type { AdminAppInfo } from '@imapio/api/types'

export const AppInfoContext = createContext<AdminAppInfo | undefined>(undefined)

/** `undefined` until known. */
export function useAppInfo(): AdminAppInfo | undefined {
  return useContext(AppInfoContext)
}

/** Whether Imapio runs the mail server here; `undefined` until known. */
export function useBundled(): boolean | undefined {
  return useAppInfo()?.bundled
}
