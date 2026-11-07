/**
 * Fetching ahead (specs/024 R4): once a list's first server page is in, the newest messages
 * not yet cached are read the way an open reads them (structure, body, the `cid:` images the
 * body shows), so opening one asks the server nothing. Only GET structure and parts, which
 * use Peek, so nothing is marked read.
 *
 * It runs on what the person leaves over: `MESSAGES_AT_ONCE` messages at a time, one request
 * each, after a short idle, waiting while something they asked for loads or the connection is
 * down. A message is tried once per session; a failure logs once per run and never shows.
 */
import { ApiError, isUidValidityChanged, type FetchedPart } from '@/lib/api'
import type { MessagePart, MessageStructure } from '@/lib/api-types'
import { approxDecodedSize, pickInlineImages } from '@/lib/message-parts'
import { charsetOf, decodePartText } from '@/lib/mime'
import { findCidReferences } from '@/lib/sanitize-mail'
import { cacheAvailable, cacheEpoch } from './db'
import { cachedPart, cachedStructure, type ReadOptions } from './read-through'
import { backgroundMayRun, nextBackgroundChance, wakeWaiting } from './request-activity'
import { CACHE_PART_MAX_BYTES, readPart, readStructure, type CachedMessage } from './store'

/** How many of a page's newest messages are fetched ahead, and how many at a time. */
const MESSAGES_PER_PAGE = 20
const MESSAGES_AT_ONCE = 2
/** The quiet wanted after a first page, and before each message. */
const START_IDLE_MS = 1000
const BETWEEN_MESSAGES_MS = 200

interface Run {
  accountId: string
  folder: string
  controller: AbortController
  /** The first page changed while this run went on: it goes next. */
  next: CachedMessage[] | null
  logged: boolean
}

let current: Run | null = null
/** Messages already tried, so a failure or a full disk can't make them fetch again. */
const tried = new Set<string>()
let triedEpoch = cacheEpoch()

function triedKey({ accountId, folder, uidValidity, uid }: CachedMessage): string {
  return JSON.stringify([accountId, folder, uidValidity, uid])
}

export function saveDataOn(): boolean {
  const { connection } = navigator as Navigator & { connection?: { saveData?: boolean } }
  return connection?.saveData === true
}

/** Whether a part is kept once read: if not, there is no use reading it ahead. */
function keepable(part: MessagePart): boolean {
  return part.role !== 'attachment' && approxDecodedSize(part) <= CACHE_PART_MAX_BYTES
}

/** Reads what an open of a message shows, in order, through `read`. False once `read` has
 * nothing to answer with. */
async function readShown(
  structure: MessageStructure,
  read: (path: string, part: MessagePart | undefined) => Promise<FetchedPart | null>,
): Promise<boolean> {
  const path = structure.html ?? structure.text
  if (path === undefined) return true
  const part = structure.parts.find((candidate) => candidate.path === path)
  if (part !== undefined && !keepable(part)) return true
  const body = await read(path, part)
  if (body === null) return false
  if (path !== structure.html) return true
  const html = decodePartText(body.bytes, part?.charset ?? charsetOf(body.contentType))
  for (const image of pickInlineImages(structure.parts, findCidReferences(html)).filter(keepable)) {
    if ((await read(image.path, image)) === null) return false
  }
  return true
}

/** Whether an open would find everything it can keep in the cache. Doesn't count as a read. */
async function isCached(message: CachedMessage): Promise<boolean> {
  const structure = await readStructure(message, { touch: false })
  if (structure === null) return false
  return readShown(structure, (path) => readPart(message, path, { touch: false }))
}

async function fetchAhead(message: CachedMessage, signal: AbortSignal): Promise<void> {
  const options: ReadOptions = { signal, background: true }
  const structure = await cachedStructure(message, options)
  await readShown(structure, (path, part) => cachedPart(message, path, part, options))
}

/** Settles after `ms`, or at once when `signal` aborts. */
export function pause(ms: number, signal: AbortSignal): Promise<void> {
  return new Promise((resolve) => {
    if (signal.aborted) {
      resolve()
      return
    }
    const done = () => {
      clearTimeout(timer)
      signal.removeEventListener('abort', done)
      resolve()
    }
    const timer = setTimeout(done, ms)
    signal.addEventListener('abort', done)
  })
}

/** Waits for a quiet moment that lasts `ms`, however long that takes. */
export async function quietFor(ms: number, signal: AbortSignal): Promise<void> {
  for (;;) {
    if (signal.aborted) return
    if (!backgroundMayRun()) {
      await nextBackgroundChance()
      continue
    }
    await pause(ms, signal)
    if (backgroundMayRun()) return
  }
}

/** The server can't serve anything now, or its numbering moved: the next page starts over. */
export function stopsTheRun(err: unknown): boolean {
  if (isUidValidityChanged(err) || err instanceof TypeError) return true
  return err instanceof ApiError && (err.code === 'imap_unavailable' || err.code === 'reauth_required')
}

function logOnce(run: Run, err: unknown) {
  if (run.logged) return
  run.logged = true
  console.warn('Fetching mail ahead failed', err)
}

/** Which of the newest `MESSAGES_PER_PAGE` still need fetching, newest first: deeper rows wait
 * until they are opened, however often the first page reloads. */
async function pick(messages: CachedMessage[], signal: AbortSignal): Promise<CachedMessage[]> {
  const queue: CachedMessage[] = []
  for (const message of messages.slice(0, MESSAGES_PER_PAGE)) {
    if (signal.aborted) break
    if (!tried.has(triedKey(message)) && !(await isCached(message))) queue.push(message)
  }
  return queue
}

async function work(run: Run, queue: CachedMessage[]): Promise<void> {
  const { signal } = run.controller
  for (;;) {
    await quietFor(BETWEEN_MESSAGES_MS, signal)
    const message = queue.shift()
    if (signal.aborted || message === undefined || !cacheAvailable()) return
    const key = triedKey(message)
    if (tried.has(key)) continue
    tried.add(key)
    try {
      await fetchAhead(message, signal)
    } catch (err) {
      if (signal.aborted) {
        tried.delete(key)
        return
      }
      logOnce(run, err)
      if (stopsTheRun(err)) {
        tried.delete(key)
        queue.length = 0
        return
      }
    }
  }
}

async function runFrom(run: Run, messages: CachedMessage[]): Promise<void> {
  const { signal } = run.controller
  await quietFor(START_IDLE_MS, signal)
  const queue = await pick(messages, signal)
  await Promise.all(Array.from({ length: MESSAGES_AT_ONCE }, () => work(run, queue)))
  const next = run.next
  run.next = null
  if (next !== null && !signal.aborted) return runFrom(run, next)
  if (current === run) current = null
}

/** A list's first server page arrived, newest first. Rows without a UIDVALIDITY have nothing
 * to be kept under, so the caller leaves them out. */
export function prefetchFirstPage(accountId: string, folder: string, messages: CachedMessage[]) {
  if (!cacheAvailable() || saveDataOn()) return
  const epoch = cacheEpoch()
  if (epoch !== triedEpoch) {
    tried.clear()
    triedEpoch = epoch
  }
  if (current !== null && current.accountId === accountId && current.folder === folder) {
    current.next = messages
    return
  }
  cancelPrefetch()
  const run: Run = { accountId, folder, controller: new AbortController(), next: null, logged: false }
  current = run
  void runFrom(run, messages).catch((err: unknown) => logOnce(run, err))
}

/** Whether messages are being fetched ahead now. */
export function prefetchRunning(): boolean {
  return current !== null
}

/** Another folder or account, or the list went away: what's queued goes, and what's in
 * flight is dropped. */
export function cancelPrefetch() {
  current?.controller.abort()
  current = null
  wakeWaiting()
}
