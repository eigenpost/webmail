import { useEffect, useRef } from 'react'
import type { Folder } from '@/lib/api-types'
import { cancelWarmFolders, warmFolders } from '@/lib/mail-cache/warm-folders'

/** Reads the open account's main folders ahead once its folders are known (specs/024 FR-009).
 * Later changes to the folder list (new counts) don't start it again. */
export function useWarmFolders(accountId: string, folders: Folder[] | null, conversations: boolean) {
  const latestFolders = useRef(folders)
  useEffect(() => {
    latestFolders.current = folders
  })
  const foldersKnown = folders !== null
  useEffect(() => {
    if (!accountId || !foldersKnown) return
    warmFolders(accountId, latestFolders.current ?? [], conversations)
    return cancelWarmFolders
  }, [accountId, foldersKnown, conversations])
}
