import { useEffect, type RefObject } from 'react'
import type { Location, NavigateFunction } from 'react-router'
import { mailPath, type MailSearch } from '@/lib/mail-route'
import { entryOf, type HistoryEntry } from './helpers'

/** What the mailbox's handlers read of the history after later renders (a move's response), and
 * the entry pushed or popped before the location catches up. */
export interface MailHistory {
  singlePane: boolean
  entry: HistoryEntry | null
  path: string
  hasMessage: boolean
  folder: string
  search: MailSearch
  composing: boolean
  composeDirty: boolean
}

/** The mailbox's history entries: keeps `historyRef` current, and moves between entries. */
export function useMailHistory({
  historyRef,
  location,
  navigate,
  singlePane,
  urlUid,
  selectedFolder,
  search,
  composing,
  composeDirty,
}: {
  historyRef: RefObject<MailHistory>
  location: Location
  navigate: NavigateFunction
  singlePane: boolean
  urlUid: number | null
  selectedFolder: string
  search: MailSearch
  composing: boolean
  composeDirty: boolean
}) {
  useEffect(() => {
    historyRef.current = {
      singlePane,
      entry: entryOf(location.state),
      path: location.pathname + location.search,
      hasMessage: urlUid !== null,
      folder: selectedFolder,
      search,
      composing,
      composeDirty,
    }
  }, [historyRef, singlePane, location.state, location.pathname, location.search, urlUid, selectedFolder, search, composing, composeDirty])

  /** Goes to `to`: a new entry, or in place of this one with `replace`. A compose entry
   * is always replaced, so it never stays behind compose. The same URL is replaced. */
  function go(to: string, replace: boolean, state: HistoryEntry | null = null) {
    const current = historyRef.current
    const inPlace = replace || current.entry?.pane === 'compose' || to === current.path
    current.entry = state
    current.path = to
    navigate(to, { replace: inPlace, state })
  }

  /** The list's URL: the open folder with the search. */
  function listPath(): string {
    const current = historyRef.current
    return mailPath(current.folder, null, current.search)
  }

  /** Below 1024 px, gives compose its history entry on the current URL. */
  function pushComposeEntry() {
    const current = historyRef.current
    if (!current.singlePane || current.entry?.pane === 'compose') return
    const entry: HistoryEntry = current.entry?.listBelow ? { pane: 'compose', listBelow: true } : { pane: 'compose' }
    current.entry = entry
    navigate(current.path, { state: entry })
  }

  /** Pops the compose entry, if any. */
  function popComposeEntry() {
    const current = historyRef.current
    if (current.entry?.pane !== 'compose') return
    current.entry = null
    navigate(-1)
  }

  return { go, listPath, pushComposeEntry, popComposeEntry }
}
