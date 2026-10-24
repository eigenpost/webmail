/**
 * Opens the keyboard shortcuts dialog (spec 020 R6) from anywhere below the app
 * shell: the mail screens' `?` key and "Keyboard shortcuts" in the user menu.
 * `null` outside `ShortcutsProvider`, where there is no dialog to open.
 */
import { createContext, useContext } from 'react'

export const ShortcutsContext = createContext<(() => void) | null>(null)

export function useShowShortcuts(): (() => void) | null {
  return useContext(ShortcutsContext)
}
