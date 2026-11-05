import { act, renderHook, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { MessageSummary } from '@/lib/api-types'
import type { LiveFolderConnectionOptions } from '@/lib/event-stream'

vi.mock('@/lib/event-stream', async () => {
  const actual = await vi.importActual<typeof import('@/lib/event-stream')>('@/lib/event-stream')
  return { ...actual, connectLiveFolder: vi.fn() }
})
vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return { ...actual, listMessages: vi.fn(), listMessagesByUid: vi.fn(), fetchPreviews: vi.fn() }
})

import { fetchPreviews, listMessages, listMessagesByUid } from '@/lib/api'
import { connectLiveFolder } from '@/lib/event-stream'
import { RECONNECTING_AFTER_MS, useLiveFolder, type LiveFolderHandlers } from '@/hooks/use-live-folder'

function row(uid: number, flags: string[] = [], date = '2026-10-11T10:00:00Z'): MessageSummary {
  return {
    uid,
    envelope: { from: [], to: [], subject: `m${uid}`, date },
    flags,
    size: 1,
    snippet: '',
    previewPending: true,
    hasAttachments: false,
  }
}

describe('useLiveFolder', () => {
  let options: LiveFolderConnectionOptions | undefined
  let stop: ReturnType<typeof vi.fn<() => void>>
  // The required handlers; `onServer` and `onExists` are optional and passed where a test needs them.
  let handlers: {
    [K in keyof Omit<LiveFolderHandlers, 'onServer' | 'onExists'>]: ReturnType<typeof vi.fn<LiveFolderHandlers[K]>>
  }

  beforeEach(() => {
    stop = vi.fn<() => void>()
    vi.mocked(connectLiveFolder).mockReset()
    vi.mocked(connectLiveFolder).mockImplementation((_a, _f, o) => {
      options = o
      return stop
    })
    vi.mocked(listMessages).mockReset()
    vi.mocked(listMessagesByUid).mockReset()
    vi.mocked(fetchPreviews).mockReset()
    handlers = {
      onInsert: vi.fn<LiveFolderHandlers['onInsert']>(),
      onPreviews: vi.fn<LiveFolderHandlers['onPreviews']>(),
      onRemoved: vi.fn<LiveFolderHandlers['onRemoved']>(),
      onFlags: vi.fn<LiveFolderHandlers['onFlags']>(),
      onReload: vi.fn<LiveFolderHandlers['onReload']>(),
      onInbox: vi.fn<LiveFolderHandlers['onInbox']>(),
      onFolderGone: vi.fn<LiveFolderHandlers['onFolderGone']>(),
    }
  })
  afterEach(() => vi.useRealTimers())

  const emit = (event: string, data: unknown) => act(() => options!.onEvent({ id: '1', event, data: JSON.stringify(data) }))

  /** Answers by-UID requests with a row for every UID asked for. */
  const answerByUid = (dates: Record<number, string> = {}) =>
    vi.mocked(listMessagesByUid).mockImplementation(async (_a, _f, uids) => ({
      messages: uids.map((uid) => row(uid, [], dates[uid])),
      uidValidity: 7,
    }))

  it('inserts new rows, then fills their previews', async () => {
    answerByUid()
    vi.mocked(fetchPreviews).mockResolvedValue({ 9: 'nine', 8: 'eight' })
    renderHook(() => useLiveFolder('acct', 'INBOX', handlers))

    emit('new', { folder: 'INBOX', uids: [9, 8] })
    await waitFor(() => expect(handlers.onPreviews).toHaveBeenCalled())
    expect(handlers.onInsert).toHaveBeenCalledWith([row(9), row(8)], 7)
    expect(listMessagesByUid).toHaveBeenCalledWith('acct', 'INBOX', [9, 8], { deferPreviews: true }, undefined, expect.any(AbortSignal))
    expect(listMessages).not.toHaveBeenCalled()
    expect(handlers.onPreviews).toHaveBeenCalledWith({ 9: 'nine', 8: 'eight' }, [9, 8])
  })

  it('fetches a burst of 200 new UIDs in two requests of 100 and inserts all of them', async () => {
    answerByUid()
    vi.mocked(fetchPreviews).mockResolvedValue({})
    renderHook(() => useLiveFolder('acct', 'INBOX', handlers))

    const uids = Array.from({ length: 200 }, (_, i) => 1000 - i)
    emit('new', { folder: 'INBOX', uids: [...uids, uids[0]] })
    await waitFor(() => expect(handlers.onPreviews).toHaveBeenCalledTimes(2))
    expect(listMessagesByUid).toHaveBeenCalledTimes(2)
    expect(vi.mocked(listMessagesByUid).mock.calls.map((c) => c[2])).toEqual([uids.slice(0, 100), uids.slice(100)])
    const inserted = handlers.onInsert.mock.calls.flatMap(([rows]) => rows.map((r) => r.uid))
    expect(inserted).toHaveLength(200)
    expect(new Set(inserted)).toEqual(new Set(uids))
  })

  it('inserts a new message with an old date', async () => {
    answerByUid({ 42: '2001-01-01T00:00:00Z' })
    vi.mocked(fetchPreviews).mockResolvedValue({})
    renderHook(() => useLiveFolder('acct', 'INBOX', handlers))

    emit('new', { folder: 'INBOX', uids: [42] })
    await waitFor(() => expect(handlers.onInsert).toHaveBeenCalledWith([row(42, [], '2001-01-01T00:00:00Z')], 7))
  })

  it('still inserts the other chunks when one fails', async () => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
    vi.mocked(listMessagesByUid)
      .mockRejectedValueOnce(new Error('boom'))
      .mockImplementationOnce(async (_a, _f, uids) => ({ messages: uids.map((uid) => row(uid)), uidValidity: 7 }))
    vi.mocked(fetchPreviews).mockResolvedValue({})
    renderHook(() => useLiveFolder('acct', 'INBOX', handlers))

    emit('new', { folder: 'INBOX', uids: Array.from({ length: 150 }, (_, i) => i + 1) })
    await waitFor(() => expect(handlers.onInsert).toHaveBeenCalledOnce())
    expect(handlers.onInsert.mock.calls[0][0]).toHaveLength(50)
    await waitFor(() => expect(warn).toHaveBeenCalledWith('Live update: fetching new messages failed', expect.any(Error)))
    warn.mockRestore()
  })

  it('ignores a new event from a folder no longer shown', async () => {
    answerByUid()
    const { rerender } = renderHook(({ folder }) => useLiveFolder('acct', folder, handlers), {
      initialProps: { folder: 'INBOX' },
    })
    const inboxStream = options!
    rerender({ folder: 'Work' })

    act(() => inboxStream.onEvent({ id: '1', event: 'new', data: JSON.stringify({ folder: 'INBOX', uids: [3] }) }))
    await Promise.resolve()
    expect(listMessagesByUid).not.toHaveBeenCalled()
    expect(handlers.onInsert).not.toHaveBeenCalled()
  })

  it('drops new rows that arrive after the folder changed', async () => {
    let resolve!: (value: { messages: MessageSummary[]; uidValidity: number }) => void
    vi.mocked(listMessagesByUid).mockReturnValueOnce(new Promise((r) => (resolve = r)))
    const { rerender } = renderHook(({ folder }) => useLiveFolder('acct', folder, handlers), {
      initialProps: { folder: 'INBOX' },
    })
    emit('new', { folder: 'INBOX', uids: [3] })
    rerender({ folder: 'Work' })

    await act(async () => resolve({ messages: [row(3)], uidValidity: 7 }))
    expect(handlers.onInsert).not.toHaveBeenCalled()
  })

  it('applies removed, flags, reload, inbox and folderGone', () => {
    renderHook(() => useLiveFolder('acct', 'INBOX', handlers))
    emit('removed', { folder: 'INBOX', uids: [3] })
    emit('flags', { folder: 'INBOX', changes: [{ uid: 4, flags: ['\\Seen'] }] })
    emit('reload', { folder: 'INBOX', reason: 'x' })
    emit('inbox', { messages: 10, unseen: 2 })
    emit('folderGone', { folder: 'INBOX' })
    expect(handlers.onRemoved).toHaveBeenCalledWith([3])
    expect(handlers.onFlags).toHaveBeenCalledWith([{ uid: 4, flags: ['\\Seen'] }])
    expect(handlers.onReload).toHaveBeenCalledOnce()
    expect(handlers.onInbox).toHaveBeenCalledWith({ messages: 10, unseen: 2 })
    expect(handlers.onFolderGone).toHaveBeenCalledOnce()
  })

  it('passes server reachability to onServer and ignores a malformed one', () => {
    const onServer = vi.fn<(reachable: boolean) => void>()
    renderHook(() => useLiveFolder('acct', 'INBOX', { ...handlers, onServer }))
    const server = (data: string) => act(() => options!.onEvent({ id: null, event: 'server', data }))

    server('{"reachable": false}')
    server('{"reachable": true}')
    server('{"reachable": "no"}')
    server('{}')

    expect(onServer.mock.calls).toEqual([[false], [true]])
    expect(handlers.onReload).not.toHaveBeenCalled()
  })

  it('takes a server event without an onServer handler', () => {
    renderHook(() => useLiveFolder('acct', 'INBOX', handlers))
    act(() => options!.onEvent({ id: null, event: 'server', data: '{"reachable": false}' }))
    expect(handlers.onReload).not.toHaveBeenCalled()
  })

  it('refetches the first page flags when flags may have changed', async () => {
    vi.mocked(listMessages).mockResolvedValue({ messages: [row(2, ['\\Seen']), row(1)], uidValidity: 7 })
    renderHook(() => useLiveFolder('acct', 'INBOX', handlers))
    emit('flagsMayHaveChanged', { folder: 'INBOX' })
    await waitFor(() =>
      expect(handlers.onFlags).toHaveBeenCalledWith([
        { uid: 2, flags: ['\\Seen'] },
        { uid: 1, flags: [] },
      ]),
    )
  })

  it('reconnects on folder change and stops on unmount', () => {
    const { rerender, unmount } = renderHook(({ folder }) => useLiveFolder('acct', folder, handlers), {
      initialProps: { folder: 'INBOX' as string | null },
    })
    rerender({ folder: 'Work' })
    expect(connectLiveFolder).toHaveBeenLastCalledWith('acct', 'Work', expect.anything())
    expect(stop).toHaveBeenCalledOnce()
    rerender({ folder: null })
    expect(stop).toHaveBeenCalledTimes(2)
    expect(connectLiveFolder).toHaveBeenCalledTimes(2)
    unmount()
  })

  it('reports reconnecting only after 10 s down', () => {
    vi.useFakeTimers()
    const { result } = renderHook(() => useLiveFolder('acct', 'INBOX', handlers))
    act(() => options!.onStatus!('open'))
    act(() => options!.onStatus!('reconnecting'))
    act(() => vi.advanceTimersByTime(RECONNECTING_AFTER_MS - 1))
    expect(result.current.reconnecting).toBe(false)
    act(() => vi.advanceTimersByTime(1))
    expect(result.current.reconnecting).toBe(true)
    act(() => options!.onStatus!('open'))
    expect(result.current.reconnecting).toBe(false)
  })

  describe('the folder total (specs/023 contracts/essentials.md §4)', () => {
    function mountWithExists() {
      vi.mocked(listMessagesByUid).mockResolvedValue({ messages: [], uidValidity: 7 })
      const onExists = vi.fn<(exists: number) => void>()
      renderHook(() => useLiveFolder('acct', 'Receipts', { ...handlers, onExists }))
      return onExists
    }

    it('`new` and `removed` report the count after the change', () => {
      const onExists = mountWithExists()

      emit('new', { uids: [], exists: 1235 })
      expect(onExists).toHaveBeenLastCalledWith(1235)

      emit('removed', { uids: [], exists: 1234 })
      expect(onExists).toHaveBeenLastCalledWith(1234)
      expect(onExists).toHaveBeenCalledTimes(2)
    })

    it.each([[{ uids: [] }], [{ uids: [], exists: -1 }], [{ uids: [], exists: 1.5 }], [{ uids: [], exists: '7' }]])(
      'ignores a missing or invalid count: %j',
      (data) => {
        const onExists = mountWithExists()

        emit('new', data)

        expect(onExists).not.toHaveBeenCalled()
      },
    )

    it('other events carry no total', () => {
      const onExists = mountWithExists()

      emit('flags', { changes: [], exists: 9 })

      expect(onExists).not.toHaveBeenCalled()
    })
  })
})
