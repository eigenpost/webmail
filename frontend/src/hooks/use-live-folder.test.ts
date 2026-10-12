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
  return { ...actual, listMessages: vi.fn(), fetchPreviews: vi.fn() }
})

import { fetchPreviews, listMessages } from '@/lib/api'
import { connectLiveFolder } from '@/lib/event-stream'
import { RECONNECTING_AFTER_MS, useLiveFolder, type LiveFolderHandlers } from '@/hooks/use-live-folder'

function row(uid: number, flags: string[] = []): MessageSummary {
  return {
    uid,
    envelope: { from: [], to: [], subject: `m${uid}`, date: '2026-10-11T10:00:00Z' },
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
  let handlers: { [K in keyof LiveFolderHandlers]: ReturnType<typeof vi.fn<LiveFolderHandlers[K]>> }

  beforeEach(() => {
    stop = vi.fn<() => void>()
    vi.mocked(connectLiveFolder).mockReset()
    vi.mocked(connectLiveFolder).mockImplementation((_a, _f, o) => {
      options = o
      return stop
    })
    vi.mocked(listMessages).mockReset()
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

  it('inserts new rows, then fills their previews', async () => {
    vi.mocked(listMessages).mockResolvedValue([row(9), row(8), row(5)])
    vi.mocked(fetchPreviews).mockResolvedValue({ 9: 'nine', 8: 'eight' })
    renderHook(() => useLiveFolder('acct', 'INBOX', handlers))

    emit('new', { folder: 'INBOX', uids: [9, 8] })
    await waitFor(() => expect(handlers.onPreviews).toHaveBeenCalled())
    expect(handlers.onInsert).toHaveBeenCalledWith([row(9), row(8)])
    expect(listMessages).toHaveBeenCalledWith('acct', 'INBOX', { limit: 50, deferPreviews: true })
    expect(handlers.onPreviews).toHaveBeenCalledWith({ 9: 'nine', 8: 'eight' }, [9, 8])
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

  it('refetches the first page flags when flags may have changed', async () => {
    vi.mocked(listMessages).mockResolvedValue([row(2, ['\\Seen']), row(1)])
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
})
