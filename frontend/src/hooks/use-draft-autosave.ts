/**
 * Saves the open compose to the account's Drafts folder while the person writes
 * (specs/021 research R5, contracts/ui.md "Autosave states"). A change starts a 3 s
 * timer, and the first unsaved change starts a 30 s cap; one save runs at a time, and
 * changes made meanwhile save after it. The first save POSTs, later saves PUT the latest
 * UID, and a 409 `draft_gone` (another tab replaced it) saves as new. Attachments upload
 * once: those already in the saved draft are named by part path (`keepAttachments`).
 * A failed save retries when the connection comes back, or with the next change.
 */
import { useCallback, useContext, useEffect, useRef, useState } from 'react'
import { AppConnectionContext, bannerText } from '@/context/connection-context'
import {
  ApiError,
  deleteDraft,
  fetchMessagePart,
  replaceDraft,
  saveDraft,
  type OutgoingComposeMessage,
} from '@/lib/api'
import type { DraftAttachment } from '@/lib/api-types'

export type DraftSaveState = 'clean' | 'dirty' | 'saving' | 'saved' | 'failed'

/** One attachment of the compose: a file in the browser, or a part already in the saved
 * draft (a reopened draft's, specs/021 R6). Compose keeps each item object stable while
 * it stays attached; the hook keys what it knows by that identity. */
export interface DraftAttachmentItem {
  filename: string
  mimeType: string
  contentId?: string
  file?: File
  /** The part in the draft this compose was opened from. */
  kept?: DraftAttachment
}

/** The compose as it stands, without its attachments. */
export type DraftContent = Omit<OutgoingComposeMessage, 'attachments' | 'keepAttachments' | 'draftUid' | 'origin'>

export interface DraftAutosaveOptions {
  accountId: string
  /** Reads the compose as it stands. */
  content: () => DraftContent
  items: () => DraftAttachmentItem[]
  /** Whether the compose holds anything a person would want back (a recipient, a subject,
   * text of their own, an attachment). Without it nothing is saved, and a draft this
   * compose made earlier is removed. Defaults to always. */
  keep?: () => boolean
  /** False while sending or after a send: nothing saves. */
  enabled: boolean
  /** The draft this compose was opened from, and its folder. */
  initialDraftUid?: number
  initialDraftFolder?: string
}

export interface DraftAutosave {
  state: DraftSaveState
  /** Call after every change the person makes. */
  changed: () => void
  /** Saves now unless clean; resolves true once nothing is unsaved. */
  flush: () => Promise<boolean>
  /** The save in flight, if any: a send waits for it, so it names the draft it made. */
  pending: () => Promise<boolean> | null
  /** The saved draft's UID, if any. */
  draftUid: () => number | undefined
  /** Every UID this compose's draft has had: a Drafts row can still show an older one. */
  draftUids: () => number[]
  /** The account the saved draft is in: a send from another one saves there first. */
  draftAccount: () => string | undefined
  /** How a send names the attachments: kept part paths, and the items to upload. */
  attachmentsForSend: () => { keepAttachments: string[]; uploads: DraftAttachmentItem[] }
}

const DEBOUNCE_MS = 3_000
const CAP_MS = 30_000

/** Matches the saved draft's parts to the items sent, by file name and Content-ID in order. */
function matchPaths(sent: DraftAttachmentItem[], saved: DraftAttachment[]): Map<DraftAttachmentItem, string> {
  const paths = new Map<DraftAttachmentItem, string>()
  const free = [...saved]
  for (const item of sent) {
    const index = free.findIndex((part) => part.filename === item.filename && (part.contentId ?? undefined) === item.contentId)
    if (index === -1) continue
    paths.set(item, free[index].path)
    free.splice(index, 1)
  }
  return paths
}

function always() {
  return true
}

export function useDraftAutosave({
  accountId,
  content,
  items,
  keep = always,
  enabled,
  initialDraftUid,
  initialDraftFolder,
}: DraftAutosaveOptions): DraftAutosave {
  const [state, setState] = useState<DraftSaveState>(initialDraftUid === undefined ? 'clean' : 'saved')
  const stateRef = useRef(state)
  const uid = useRef(initialDraftUid)
  const pastUids = useRef(new Set(initialDraftUid === undefined ? [] : [initialDraftUid]))
  // Where the saved draft is: its account and folder (From can change, specs/021).
  const uidAccount = useRef<string | undefined>(initialDraftUid === undefined ? undefined : accountId)
  const uidFolder = useRef<string | undefined>(initialDraftFolder)
  // Item → its part path in the draft `uid` names.
  const paths = useRef(new Map<DraftAttachmentItem, string>())
  const seeded = useRef(false)
  const inFlight = useRef<Promise<boolean> | null>(null)
  const changedDuring = useRef(false)
  const debounce = useRef<ReturnType<typeof setTimeout> | undefined>(undefined)
  const cap = useRef<ReturnType<typeof setTimeout> | undefined>(undefined)
  // A draft reopened from Drafts is the person's own: emptying it never deletes it.
  const madeHere = useRef(initialDraftUid === undefined)
  const latest = useRef({ accountId, content, items, keep, enabled })
  latest.current = { accountId, content, items, keep, enabled }
  // Set below; a save that ends with new changes schedules the next one through it.
  const scheduleRef = useRef<() => void>(() => {})

  const set = useCallback((next: DraftSaveState) => {
    stateRef.current = next
    setState(next)
  }, [])

  // A reopened draft's parts are already in it.
  if (!seeded.current) {
    seeded.current = true
    for (const item of items()) if (item.kept) paths.current.set(item, item.kept.path)
  }

  const clearTimers = useCallback(() => {
    clearTimeout(debounce.current)
    clearTimeout(cap.current)
    debounce.current = undefined
    cap.current = undefined
  }, [])

  const save = useCallback(async (): Promise<boolean> => {
    clearTimers()
    if (inFlight.current) {
      changedDuring.current = true
      return inFlight.current.then(() => (stateRef.current === 'dirty' ? save() : stateRef.current !== 'failed'))
    }
    const { accountId: account, content: read, items: readItems, keep: worthKeeping, enabled: on } = latest.current
    if (!on) return true
    changedDuring.current = false
    set('saving')
    const all = readItems()
    const attempt = async (asNew: boolean) => {
      const keep = asNew ? [] : all.filter((item) => paths.current.has(item))
      const uploads = all.filter((item) => item.file && !keep.includes(item))
      const message: OutgoingComposeMessage = {
        ...read(),
        attachments: uploads.map((item) => ({
          filename: item.filename,
          mimeType: item.mimeType,
          content: item.file as File,
          contentId: item.contentId,
        })),
        keepAttachments: keep.map((item) => paths.current.get(item) as string),
      }
      const saved =
        uid.current === undefined || asNew
          ? await saveDraft(account, { ...message, keepAttachments: undefined })
          : await replaceDraft(account, uid.current, message)
      uid.current = saved.uid
      pastUids.current.add(saved.uid)
      uidAccount.current = account
      uidFolder.current = saved.folder
      paths.current = matchPaths([...uploads, ...keep], saved.attachments)
    }
    /** From changed: the draft moves to `account`. Attachments only in the old draft are
     * fetched first, so they go with it; then the old draft is removed. */
    const move = async () => {
      const oldAccount = uidAccount.current
      const oldUid = uid.current
      const oldFolder = uidFolder.current
      if (oldAccount === undefined || oldUid === undefined || oldAccount === account) return
      for (const item of all) {
        const path = paths.current.get(item)
        if (item.file || path === undefined || oldFolder === undefined) continue
        const { bytes } = await fetchMessagePart(oldAccount, oldFolder, oldUid, path)
        item.file = new File([bytes], item.filename, { type: item.mimeType })
      }
      uid.current = undefined
      paths.current = new Map()
      deleteDraft(oldAccount, oldUid).catch((err: unknown) => {
        console.warn('autosave: the draft in the previous account was not removed', err)
      })
    }
    /** Nothing worth keeping: no draft. One this compose made earlier goes, so clearing a
     * message and closing it leaves nothing behind in Drafts. */
    const discardEmpty = async () => {
      const made = uid.current
      const madeIn = uidAccount.current
      if (made !== undefined && madeIn !== undefined && madeHere.current) {
        await deleteDraft(madeIn, made)
        uid.current = undefined
        uidAccount.current = undefined
        uidFolder.current = undefined
        paths.current = new Map()
      }
      set(changedDuring.current ? 'dirty' : uid.current === undefined ? 'clean' : 'saved')
    }
    const run = (async () => {
      try {
        if (!worthKeeping()) {
          await discardEmpty()
          return true
        }
        await move()
        try {
          await attempt(false)
        } catch (err) {
          if (!(err instanceof ApiError && err.code === 'draft_gone')) throw err
          // Replaced in another tab: keep theirs, save this one as a new draft.
          uid.current = undefined
          await attempt(true)
        }
        set(changedDuring.current ? 'dirty' : 'saved')
        return true
      } catch (err) {
        console.warn('autosave: draft not saved', err)
        set('failed')
        return false
      } finally {
        inFlight.current = null
      }
    })()
    inFlight.current = run
    const ok = await run
    if (ok && stateRef.current === 'dirty') scheduleRef.current()
    return ok
  }, [clearTimers, set])

  const schedule = useCallback(() => {
    clearTimeout(debounce.current)
    debounce.current = setTimeout(() => void save(), DEBOUNCE_MS)
    if (cap.current === undefined) cap.current = setTimeout(() => void save(), CAP_MS)
  }, [save])
  useEffect(() => {
    scheduleRef.current = schedule
  }, [schedule])

  const changed = useCallback(() => {
    if (!latest.current.enabled) return
    if (inFlight.current) changedDuring.current = true
    if (stateRef.current !== 'saving') set('dirty')
    schedule()
  }, [schedule, set])

  const flush = useCallback(async () => {
    if (inFlight.current) await inFlight.current
    if (stateRef.current === 'clean' || stateRef.current === 'saved') return true
    return save()
  }, [save])

  // Hidden tab: save now. Leaving the page with something unsaved: the save starts at once, so it is
  // usually done by the time the person answers the browser's question, and the browser asks. Once
  // saved, nothing asks, so a compose window closes freely. The page going away saves as a last try.
  useEffect(() => {
    const unsaved = () => stateRef.current === 'dirty' || stateRef.current === 'failed'
    const onHidden = () => {
      if (document.visibilityState === 'hidden' && unsaved()) void save()
    }
    const onBeforeUnload = (event: BeforeUnloadEvent) => {
      if (unsaved()) void save()
      if (['dirty', 'saving', 'failed'].includes(stateRef.current)) event.preventDefault()
    }
    const onPageHide = () => {
      if (unsaved()) void save()
    }
    document.addEventListener('visibilitychange', onHidden)
    window.addEventListener('beforeunload', onBeforeUnload)
    window.addEventListener('pagehide', onPageHide)
    return () => {
      document.removeEventListener('visibilitychange', onHidden)
      window.removeEventListener('beforeunload', onBeforeUnload)
      window.removeEventListener('pagehide', onPageHide)
      clearTimers()
    }
  }, [save, clearTimers])

  // Back online or the server answers again: retry a failed save.
  const connection = useContext(AppConnectionContext)
  const down = connection === null ? false : bannerText(connection) !== null
  useEffect(() => {
    if (!down && stateRef.current === 'failed') void save()
  }, [down, save])

  const attachmentsForSend = useCallback(() => {
    const all = latest.current.items()
    const keep = all.filter((item) => paths.current.has(item))
    return {
      keepAttachments: keep.map((item) => paths.current.get(item) as string),
      uploads: all.filter((item) => item.file && !keep.includes(item)),
    }
  }, [])

  const pending = useCallback(() => inFlight.current, [])

  return { state, changed, flush, pending, draftAccount: () => uidAccount.current, draftUid: () => uid.current, draftUids: () => [...pastUids.current], attachmentsForSend }
}
