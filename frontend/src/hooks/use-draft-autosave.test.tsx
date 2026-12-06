import { act, renderHook } from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { AppConnectionContext, type AppConnectionValue } from '@/context/connection-context'
import { useDraftAutosave, type DraftAttachmentItem, type DraftAutosaveOptions } from '@/hooks/use-draft-autosave'
import type { SavedDraftResponse } from '@eigenpost/api/types'

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return { ...actual, saveDraft: vi.fn(), replaceDraft: vi.fn(), deleteDraft: vi.fn(), fetchMessagePart: vi.fn() }
})

import { ApiError, deleteDraft, replaceDraft, saveDraft } from '@/lib/api'

const content = () => ({ from: 'alice@example.com', to: ['bob@example.com'], subject: 'Plan', textBody: 'Hi' })

function saved(uid: number, attachments: SavedDraftResponse['attachments'] = []): SavedDraftResponse {
  return { uid, folder: 'Drafts', attachments }
}

function deferred<T>() {
  let resolve: (value: T) => void = () => {}
  let reject: (reason: unknown) => void = () => {}
  const promise = new Promise<T>((done, fail) => {
    resolve = done
    reject = fail
  })
  return { promise, resolve, reject }
}

let connection: AppConnectionValue

function Wrapper({ children }: { children: ReactNode }) {
  return <AppConnectionContext.Provider value={connection}>{children}</AppConnectionContext.Provider>
}

function setup(options: Partial<DraftAutosaveOptions> = {}, items: DraftAttachmentItem[] = []) {
  const list = { items }
  const hook = renderHook(
    (props: Partial<DraftAutosaveOptions>) =>
      useDraftAutosave({ accountId: 'acct-1', content, items: () => list.items, enabled: true, ...options, ...props }),
    { wrapper: Wrapper, initialProps: {} },
  )
  return { ...hook, list }
}

/** Advances fake time and lets the saves it starts settle. */
async function advance(ms: number) {
  await act(async () => {
    await vi.advanceTimersByTimeAsync(ms)
  })
}

beforeEach(() => {
  vi.useFakeTimers()
  vi.mocked(saveDraft).mockReset()
  vi.mocked(replaceDraft).mockReset()
  vi.mocked(deleteDraft).mockReset()
  vi.spyOn(console, 'warn').mockImplementation(() => {})
  connection = {
    offline: false,
    eigenpostDown: false,
    mailDown: false,
    setEigenpostDown: () => {},
    setMailDown: () => {},
  }
})

afterEach(() => {
  vi.useRealTimers()
  vi.restoreAllMocks()
})

describe('useDraftAutosave', () => {
  it('never saves an untouched compose', async () => {
    const { result } = setup()
    await advance(60_000)
    expect(result.current.state).toBe('clean')
    let flushed: boolean | undefined
    await act(async () => {
      flushed = await result.current.flush()
    })
    expect(flushed).toBe(true)
    expect(saveDraft).not.toHaveBeenCalled()
    expect(replaceDraft).not.toHaveBeenCalled()
  })

  it('saves nothing while the compose holds nothing worth keeping', async () => {
    const { result } = setup({ keep: () => false })
    act(() => result.current.changed())
    await advance(3_000)
    expect(saveDraft).not.toHaveBeenCalled()
    expect(result.current.state).toBe('clean')
  })

  it('removes the draft it made once the compose is emptied', async () => {
    vi.mocked(saveDraft).mockResolvedValue(saved(10))
    vi.mocked(deleteDraft).mockResolvedValue(undefined)
    const worth = { keep: true }
    const { result } = setup({ keep: () => worth.keep })
    act(() => result.current.changed())
    await advance(3_000)
    expect(result.current.draftUid()).toBe(10)

    worth.keep = false
    act(() => result.current.changed())
    await advance(3_000)
    expect(deleteDraft).toHaveBeenCalledWith('acct-1', 10)
    expect(result.current.draftUid()).toBeUndefined()
    expect(result.current.state).toBe('clean')
  })

  it('never removes a draft reopened from Drafts, however empty', async () => {
    const { result } = setup({ keep: () => false, initialDraftUid: 7, initialDraftFolder: 'Drafts' })
    act(() => result.current.changed())
    await advance(3_000)
    expect(deleteDraft).not.toHaveBeenCalled()
    expect(result.current.draftUid()).toBe(7)
  })

  it('saves 3 s after the last change', async () => {
    vi.mocked(saveDraft).mockResolvedValue(saved(10))
    const { result } = setup()

    act(() => result.current.changed())
    expect(result.current.state).toBe('dirty')
    await advance(2_000)
    act(() => result.current.changed())
    await advance(2_999)
    expect(saveDraft).not.toHaveBeenCalled()
    await advance(1)

    expect(saveDraft).toHaveBeenCalledTimes(1)
    expect(vi.mocked(saveDraft).mock.calls[0][0]).toBe('acct-1')
    expect(vi.mocked(saveDraft).mock.calls[0][1]).toMatchObject({ subject: 'Plan', textBody: 'Hi', attachments: [] })
    expect(result.current.state).toBe('saved')
    expect(result.current.draftUid()).toBe(10)
  })

  it('saves at the 30 s cap while changes keep coming', async () => {
    vi.mocked(saveDraft).mockResolvedValue(saved(10))
    const { result } = setup()

    for (let elapsed = 0; elapsed < 30_000; elapsed += 2_000) {
      act(() => result.current.changed())
      await advance(2_000)
    }

    expect(saveDraft).toHaveBeenCalledTimes(1)
  })

  it('POSTs the first save and PUTs the latest UID after that', async () => {
    vi.mocked(saveDraft).mockResolvedValue(saved(10))
    vi.mocked(replaceDraft).mockResolvedValueOnce(saved(11)).mockResolvedValueOnce(saved(12))
    const { result } = setup()

    for (let i = 0; i < 3; i++) {
      act(() => result.current.changed())
      await advance(3_000)
    }

    expect(saveDraft).toHaveBeenCalledTimes(1)
    expect(vi.mocked(replaceDraft).mock.calls.map((call) => call[1])).toEqual([10, 11])
    expect(result.current.draftUid()).toBe(12)
    // A Drafts row can still show an older UID: each one the draft has had still counts.
    expect(result.current.draftUids()).toEqual([10, 11, 12])
  })

  it('runs one save at a time; a change during it saves once it is done', async () => {
    const first = deferred<SavedDraftResponse>()
    vi.mocked(saveDraft).mockReturnValueOnce(first.promise)
    vi.mocked(replaceDraft).mockResolvedValue(saved(11))
    const { result } = setup()

    act(() => result.current.changed())
    await advance(3_000)
    expect(result.current.state).toBe('saving')

    act(() => result.current.changed())
    // Still saving: the status stays, and no second request starts.
    expect(result.current.state).toBe('saving')
    await advance(30_000)
    expect(saveDraft).toHaveBeenCalledTimes(1)
    expect(replaceDraft).not.toHaveBeenCalled()

    await act(async () => {
      first.resolve(saved(10))
      await vi.advanceTimersByTimeAsync(0)
    })
    await advance(3_000)

    expect(replaceDraft).toHaveBeenCalledTimes(1)
    expect(vi.mocked(replaceDraft).mock.calls[0][1]).toBe(10)
    expect(result.current.state).toBe('saved')
  })

  it('saves as a new draft when the saved one is gone (409 draft_gone)', async () => {
    vi.mocked(replaceDraft).mockRejectedValueOnce(
      new ApiError({ status: 409, code: 'draft_gone', message: 'Draft no longer exists' }),
    )
    const file = new File(['pdf'], 'plan.pdf', { type: 'application/pdf' })
    const item: DraftAttachmentItem = { filename: 'plan.pdf', mimeType: 'application/pdf', file }
    const { result } = setup({}, [item])
    vi.mocked(saveDraft)
      .mockResolvedValueOnce(
        saved(10, [{ path: '2', filename: 'plan.pdf', mimeType: 'application/pdf', size: 3, contentId: null }]),
      )
      .mockResolvedValueOnce(saved(20))

    act(() => result.current.changed())
    await advance(3_000)
    act(() => result.current.changed())
    await advance(3_000)

    expect(replaceDraft).toHaveBeenCalledTimes(1)
    expect(saveDraft).toHaveBeenCalledTimes(2)
    // The new draft carries the file again: the gone draft's parts can't be kept.
    const retry = vi.mocked(saveDraft).mock.calls[1][1]
    expect(retry.keepAttachments).toBeUndefined()
    expect(retry.attachments).toEqual([{ filename: 'plan.pdf', mimeType: 'application/pdf', content: file, contentId: undefined }])
    expect(result.current.draftUid()).toBe(20)
    expect(result.current.state).toBe('saved')
  })

  it('names attachments already saved by path on later saves (no re-upload)', async () => {
    const file = new File(['pdf'], 'plan.pdf', { type: 'application/pdf' })
    const item: DraftAttachmentItem = { filename: 'plan.pdf', mimeType: 'application/pdf', file }
    vi.mocked(saveDraft).mockResolvedValue(
      saved(10, [{ path: '2', filename: 'plan.pdf', mimeType: 'application/pdf', size: 3, contentId: null }]),
    )
    vi.mocked(replaceDraft).mockResolvedValue(
      saved(11, [{ path: '3', filename: 'plan.pdf', mimeType: 'application/pdf', size: 3, contentId: null }]),
    )
    const { result } = setup({}, [item])

    act(() => result.current.changed())
    await advance(3_000)
    expect(vi.mocked(saveDraft).mock.calls[0][1].attachments).toHaveLength(1)

    act(() => result.current.changed())
    await advance(3_000)
    const second = vi.mocked(replaceDraft).mock.calls[0][2]
    expect(second.attachments).toEqual([])
    expect(second.keepAttachments).toEqual(['2'])

    act(() => result.current.changed())
    await advance(3_000)
    // The path in the latest draft, not the first.
    expect(vi.mocked(replaceDraft).mock.calls[1][2].keepAttachments).toEqual(['3'])
    expect(result.current.attachmentsForSend()).toEqual({ keepAttachments: ['3'], uploads: [] })
  })

  it('a reopened draft starts saved, keeps its parts by path and PUTs its UID', async () => {
    const kept: DraftAttachmentItem = {
      filename: 'plan.pdf',
      mimeType: 'application/pdf',
      kept: { path: '2', filename: 'plan.pdf', mimeType: 'application/pdf', size: 3, contentId: null },
    }
    vi.mocked(replaceDraft).mockResolvedValue(saved(31))
    const { result } = setup({ initialDraftUid: 30, initialDraftFolder: 'Drafts' }, [kept])
    expect(result.current.state).toBe('saved')

    act(() => result.current.changed())
    await advance(3_000)

    expect(saveDraft).not.toHaveBeenCalled()
    expect(vi.mocked(replaceDraft).mock.calls[0][1]).toBe(30)
    expect(vi.mocked(replaceDraft).mock.calls[0][2]).toMatchObject({ attachments: [], keepAttachments: ['2'] })
  })

  it('a failed save shows failed and retries when the connection comes back', async () => {
    connection = { ...connection, offline: true }
    vi.mocked(saveDraft).mockRejectedValueOnce(new TypeError('Failed to fetch')).mockResolvedValueOnce(saved(10))
    const { result, rerender } = setup()

    act(() => result.current.changed())
    await advance(3_000)
    expect(result.current.state).toBe('failed')
    expect(saveDraft).toHaveBeenCalledTimes(1)

    connection = { ...connection, offline: false }
    rerender({})
    await advance(0)

    expect(saveDraft).toHaveBeenCalledTimes(2)
    expect(result.current.state).toBe('saved')
  })

  it('a failed save retries with the next change', async () => {
    vi.mocked(saveDraft).mockRejectedValueOnce(new TypeError('Failed to fetch')).mockResolvedValueOnce(saved(10))
    const { result } = setup()

    act(() => result.current.changed())
    await advance(3_000)
    expect(result.current.state).toBe('failed')

    act(() => result.current.changed())
    await advance(3_000)
    expect(result.current.state).toBe('saved')
  })

  it('flush saves a dirty compose at once', async () => {
    vi.mocked(saveDraft).mockResolvedValue(saved(10))
    const { result } = setup()
    act(() => result.current.changed())

    let flushed: boolean | undefined
    await act(async () => {
      flushed = await result.current.flush()
    })

    expect(flushed).toBe(true)
    expect(saveDraft).toHaveBeenCalledTimes(1)
    // The timers were cleared: no second save.
    await advance(60_000)
    expect(saveDraft).toHaveBeenCalledTimes(1)
  })

  it('a hidden tab saves now', async () => {
    vi.mocked(saveDraft).mockResolvedValue(saved(10))
    const { result } = setup()
    act(() => result.current.changed())

    const visibility = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('hidden')
    await act(async () => {
      document.dispatchEvent(new Event('visibilitychange'))
      await vi.advanceTimersByTimeAsync(0)
    })
    visibility.mockRestore()

    expect(saveDraft).toHaveBeenCalledTimes(1)
  })

  it('beforeunload warns while dirty, not once saved', async () => {
    vi.mocked(saveDraft).mockResolvedValue(saved(10))
    const { result } = setup()
    const leave = () => {
      const event = new Event('beforeunload', { cancelable: true })
      window.dispatchEvent(event)
      return event.defaultPrevented
    }
    expect(leave()).toBe(false)

    act(() => result.current.changed())
    expect(leave()).toBe(true)

    await advance(3_000)
    expect(leave()).toBe(false)
  })

  it('does nothing while disabled (sending or sent)', async () => {
    const { result } = setup({ enabled: false })
    act(() => result.current.changed())
    await advance(60_000)
    expect(result.current.state).toBe('clean')
    expect(saveDraft).not.toHaveBeenCalled()
  })
})
