import { useEffect, useRef, type Dispatch, type RefObject } from 'react'
import { fetchAllPreviews } from '@/hooks/use-messages'
import type { ConversationRow, MessageSummary } from '@eigenpost/api/types'
import { dropFolderIfRenumbered } from '@/lib/mail-cache/store'
import { conversationListRow, knownPreviews, rowKey, type ListEvent, type ListState } from './list-state'
import { PAGE_SIZE } from './types'

/** Which account and folder a page answered for. */
interface PageFor {
  accountId: string
  folder: string
}

/** A page result as `useMessages` or `useConversations` holds it. */
interface PageResult<T> {
  data: T[] | null
  uidValidity: number | null
  error: Error | null
  dataFor: PageFor | null
}

/** The previews `known` from the rows shown before, put back on a fresh page's rows
 * at once (same render), so they don't flash empty. */
function keepKnownPreviews(
  listDispatch: Dispatch<ListEvent>,
  generation: number,
  pageFolder: string,
  uids: number[],
  known: Map<string, string>,
) {
  const kept = uids.filter((uid) => known.has(rowKey(pageFolder, uid)))
  if (kept.length === 0) return
  const previews = Object.fromEntries(kept.map((uid) => [uid, known.get(rowKey(pageFolder, uid)) ?? '']))
  listDispatch({ type: 'previewsLoaded', generation, folder: pageFolder, previews, uids: kept })
}

export function usePageFeed({
  accountId,
  folder,
  messages,
  conversations,
  convNextBefore,
  resetList,
  listDispatch,
  pageBusy,
  pageKind,
  listGeneration,
  latest,
}: {
  accountId: string
  folder: string | null
  messages: PageResult<MessageSummary>
  conversations: PageResult<ConversationRow>
  convNextBefore: string | null
  resetList: (listFolder?: string | null) => number
  listDispatch: Dispatch<ListEvent>
  /** A page request is out. */
  pageBusy: RefObject<boolean>
  /** What the window asks for: the first page or the next one. */
  pageKind: RefObject<'first' | 'more'>
  listGeneration: RefObject<number>
  latest: RefObject<{ list: ListState }>
}) {
  const { data, uidValidity: dataUidValidity, error, dataFor } = messages
  const { data: convData, uidValidity: convUidValidity, error: convError, dataFor: convFor } = conversations
  // Feeds `useMessages`' pages into the list. A load-more page is appended; a first
  // page (a new folder, or a reload) starts a fresh list. A failed page keeps the
  // loaded rows and shows a retry row. Each page arrives without previews
  // (deferred); they are fetched here, per page, and merged by key — so a
  // page's previews still land after the next page has loaded. Results tagged with an
  // older generation (the folder or list changed since) are dropped.
  //
  // A page or error is applied once, and only if it belongs to the account and folder
  // shown now (`dataFor`): on a switch, `useMessages` still holds the previous folder's
  // result until the new one lands, and that result is ignored.
  const applied = useRef<{ data: MessageSummary[] | null; error: Error | null }>({ data: null, error: null })
  useEffect(() => {
    const isNewPage = data !== null && data !== applied.current.data
    const isNewError = error !== null && error !== applied.current.error
    applied.current = { data, error }
    if (!isNewPage && !isNewError) return
    if (dataFor === null || dataFor.accountId !== accountId || dataFor.folder !== folder) return

    pageBusy.current = false
    if (error !== null) {
      listDispatch({ type: 'pageFailed', generation: listGeneration.current, error })
      return
    }
    if (data === null) return
    const pageFolder = dataFor.folder
    const onCached = pageKind.current === 'first' && latest.current.list.fromCache
    // A UID's preview never changes: a reloaded first page keeps the ones already shown
    // rather than blanking every row while they are fetched again. Under another
    // UIDVALIDITY they belong to other messages.
    const known =
      pageKind.current === 'first' && latest.current.list.uidValidity === dataUidValidity
        ? knownPreviews(latest.current.list)
        : new Map<string, string>()
    const generation = pageKind.current === 'more' || onCached ? listGeneration.current : resetList(pageFolder)
    const pageUidValidity = dataUidValidity ?? undefined
    if (dataUidValidity !== null) void dropFolderIfRenumbered(dataFor.accountId, pageFolder, dataUidValidity)
    listDispatch({
      type: 'pageLoaded',
      generation,
      rows: data.map((message) => ({ folder: pageFolder, message, uidValidity: pageUidValidity })),
      hasMore: data.length >= PAGE_SIZE,
      uidValidity: pageUidValidity,
    })
    keepKnownPreviews(
      listDispatch,
      generation,
      pageFolder,
      data.filter((m) => m.previewPending).map((m) => m.uid),
      known,
    )

    const pending = data.filter((m) => m.previewPending && !known.has(rowKey(pageFolder, m.uid))).map((m) => m.uid)
    if (pending.length === 0) return
    fetchAllPreviews(dataFor.accountId, pageFolder, pending)
      .catch(() => ({}) as Record<number, string>) // keep the rows, with empty previews
      .then((previews) => {
        listDispatch({ type: 'previewsLoaded', generation, folder: pageFolder, previews, uids: pending })
      })
  }, [data, dataUidValidity, error, dataFor, accountId, folder, resetList, listDispatch, pageBusy, pageKind, listGeneration, latest])

  // The same for conversation pages: the page's cursor is the server's
  // opaque `nextBefore`, and previews are those of each row's latest message.
  const appliedConv = useRef<{ data: ConversationRow[] | null; error: Error | null }>({ data: null, error: null })
  useEffect(() => {
    const isNewPage = convData !== null && convData !== appliedConv.current.data
    const isNewError = convError !== null && convError !== appliedConv.current.error
    appliedConv.current = { data: convData, error: convError }
    if (!isNewPage && !isNewError) return
    if (convFor === null || convFor.accountId !== accountId || convFor.folder !== folder) return

    pageBusy.current = false
    if (convError !== null) {
      listDispatch({ type: 'pageFailed', generation: listGeneration.current, error: convError })
      return
    }
    if (convData === null) return
    const pageFolder = convFor.folder
    const onCached = pageKind.current === 'first' && latest.current.list.fromCache
    const known =
      pageKind.current === 'first' && latest.current.list.uidValidity === convUidValidity
        ? knownPreviews(latest.current.list)
        : new Map<string, string>()
    const generation = pageKind.current === 'more' || onCached ? listGeneration.current : resetList(pageFolder)
    const pageUidValidity = convUidValidity ?? undefined
    if (convUidValidity !== null) void dropFolderIfRenumbered(convFor.accountId, pageFolder, convUidValidity)
    listDispatch({
      type: 'pageLoaded',
      generation,
      rows: convData.map((row) => conversationListRow(pageFolder, row, pageUidValidity)),
      hasMore: convNextBefore !== null,
      uidValidity: pageUidValidity,
      cursor: convNextBefore ?? undefined,
    })
    keepKnownPreviews(
      listDispatch,
      generation,
      pageFolder,
      convData.filter((row) => row.latest.previewPending).map((row) => row.latest.uid),
      known,
    )

    const pending = convData
      .filter((row) => row.latest.previewPending && !known.has(rowKey(pageFolder, row.latest.uid)))
      .map((row) => row.latest.uid)
    if (pending.length === 0) return
    fetchAllPreviews(convFor.accountId, pageFolder, pending)
      .catch(() => ({}) as Record<number, string>) // keep the rows, with empty previews
      .then((previews) => {
        listDispatch({ type: 'previewsLoaded', generation, folder: pageFolder, previews, uids: pending })
      })
  }, [convData, convUidValidity, convNextBefore, convError, convFor, accountId, folder, resetList, listDispatch, pageBusy, pageKind, listGeneration, latest])
}
