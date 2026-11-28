import { useEffect, type Dispatch, type RefObject, type SetStateAction } from 'react'
import { listMessagesByUid } from '@/lib/api'
import { keyOf, rowKey, type ListRow } from '@/components/message-list/list-state'
import { readCachedRow } from '@/lib/mail-cache/store'
import { rememberedUidValidity, rememberUidValidity } from '@/lib/opened-uidvalidity'
import { isReauthRequired, messageNotFound, openErrorText } from './helpers'

/**
 * The message the URL names. One opened here (a row, Previous/Next) is already the
 * open one; any other (Back, Forward, a reload, a link) is looked up in the rows
 * shown, else fetched by UID. No such message, or one under another UIDVALIDITY than
 * this tab remembers for it (the folder was rebuilt), shows "Message not found" in the
 * pane, over the folder. A message this tab never opened is taken as it is.
 */
export function useAddressMessage({
  accountId,
  urlFolder,
  urlUid,
  selectedRef,
  orderRef,
  offlineRef,
  setSelectedMessage,
  setMissingMessage,
  setOpenMessageGone,
  setListRefused,
}: {
  accountId: string
  urlFolder: string
  urlUid: number | null
  selectedRef: RefObject<ListRow | null>
  orderRef: RefObject<ListRow[]>
  offlineRef: RefObject<boolean>
  setSelectedMessage: Dispatch<SetStateAction<ListRow | null>>
  setMissingMessage: Dispatch<SetStateAction<string | null>>
  setOpenMessageGone: Dispatch<SetStateAction<boolean>>
  setListRefused: Dispatch<SetStateAction<boolean>>
}) {
  useEffect(() => {
    setOpenMessageGone(false)
    setMissingMessage(null)
    if (urlUid === null) {
      setSelectedMessage(null)
      return
    }
    const key = rowKey(urlFolder, urlUid)
    const remembered = rememberedUidValidity(accountId, urlFolder, urlUid)
    const sameFolderState = (row: ListRow) => remembered === null || row.uidValidity === remembered
    const open = selectedRef.current
    if (open !== null && keyOf(open) === key && sameFolderState(open)) return
    setSelectedMessage(null)
    selectedRef.current = null
    const listed = orderRef.current.find((row) => keyOf(row) === key && sameFolderState(row))
    if (listed) {
      rememberUidValidity(accountId, urlFolder, urlUid, listed.uidValidity)
      setSelectedMessage(listed)
      selectedRef.current = listed
      return
    }
    let cancelled = false
    let answered = false
    let painted = false
    // A reload opens the message from its cached row, without waiting for the reply below
    // when this tab knows its UIDVALIDITY; the reply still decides whether it exists.
    const cachedRow = remembered === null ? Promise.resolve(null) : readCachedRow(accountId, urlFolder, urlUid, remembered)
    void cachedRow.then((cached) => {
      if (cancelled || answered || cached === null) return
      painted = true
      setMissingMessage(null)
      setSelectedMessage(cached)
      selectedRef.current = cached
    })
    listMessagesByUid(accountId, urlFolder, [urlUid])
      .then(({ messages, uidValidity }) => {
        if (cancelled) return
        answered = true
        const message = messages.find((m) => m.uid === urlUid)
        if ((remembered !== null && uidValidity !== remembered) || !message) {
          setSelectedMessage(null)
          selectedRef.current = null
          setMissingMessage(messageNotFound())
          return
        }
        const row: ListRow = { folder: urlFolder, message, uidValidity }
        rememberUidValidity(accountId, urlFolder, urlUid, uidValidity)
        setSelectedMessage(row)
        selectedRef.current = row
      })
      .catch((err: unknown) => {
        if (cancelled) return
        console.warn('Opening the message in the URL failed', err)
        // Not `answered`: offline the lookup fails before the cache is read, and the cached
        // row should still paint over the error.
        if (isReauthRequired(err)) setListRefused(true)
        else if (!painted) setMissingMessage(openErrorText(err, offlineRef.current))
      })
    return () => {
      cancelled = true
    }
  }, [accountId, urlFolder, urlUid, selectedRef, orderRef, offlineRef, setSelectedMessage, setMissingMessage, setOpenMessageGone, setListRefused])
}
