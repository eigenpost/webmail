/**
 * The person's own folders in the order they chose, per account, kept in their
 * preferences so every device shows the same. Folders the server made stay first, by
 * role (`sortFolders`).
 */
import { useContext } from 'react'
import { PreferencesContext } from '@/context/preferences-context'
import type { Folder } from '@eigenpost/api/types'
import { isOwnFolder } from '@/lib/folder-role'
import { folderOrderOf } from '@/lib/preferences'

export interface FolderOrder {
  /** The person's own folders, as shown. */
  own: string[]
  /** Puts `name` before `before`, or last for `null`. */
  move: (name: string, before: string | null) => void
  moveUp: (name: string) => void
  moveDown: (name: string) => void
  /** A rename keeps the folder's place. */
  rename: (from: string, to: string) => void
}

/** `folders` as shown (sorted), `rejects` the server's Rejects folder (never the person's own);
 * without a `PreferencesProvider` nothing is saved. */
export function useFolderOrder(accountId: string, folders: Folder[] | null, rejects: string | null = null): FolderOrder {
  const preferences = useContext(PreferencesContext)
  const own = (folders ?? []).filter((folder) => isOwnFolder(folder, rejects)).map((folder) => folder.name)

  // The whole current list is written each time, which also drops folders that are gone.
  function save(names: string[]) {
    preferences?.setFolderOrder(accountId, names)
  }

  function move(name: string, before: string | null) {
    if (name === before) return
    const rest = own.filter((candidate) => candidate !== name)
    const index = before === null ? rest.length : rest.indexOf(before)
    if (index === -1) return
    rest.splice(index, 0, name)
    save(rest)
  }

  return {
    own,
    move,
    moveUp: (name) => {
      const index = own.indexOf(name)
      if (index > 0) move(name, own[index - 1])
    },
    moveDown: (name) => {
      const index = own.indexOf(name)
      if (index !== -1 && index < own.length - 1) move(name, own[index + 2] ?? null)
    },
    rename: (from, to) => {
      const stored = preferences ? folderOrderOf(preferences.preferences, accountId) : null
      if (stored?.includes(from)) save(stored.map((name) => (name === from ? to : name)))
    },
  }
}
