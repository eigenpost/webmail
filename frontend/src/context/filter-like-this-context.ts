/**
 * "Filter mail like this" on the mail screen: a new filter rule for a message's sender, made
 * in a form over the screen itself. `FilterLikeThisProvider` (filter-like-this-provider.tsx)
 * holds the form for the shown account; menus read whether filters work there.
 */
import { createContext, useContext } from 'react'

export interface FilterLikeThisValue {
  /** Why the account can't have filters (no filter server, offline); `undefined` when it can. */
  unavailableReason: string | undefined
  /** Opens a new rule for mail from `sender`. */
  open: (sender: { email: string }) => void
}

export const FilterLikeThisContext = createContext<FilterLikeThisValue | null>(null)

/** `null` outside a mail screen, where the action isn't offered. */
export function useFilterLikeThis(): FilterLikeThisValue | null {
  return useContext(FilterLikeThisContext)
}
