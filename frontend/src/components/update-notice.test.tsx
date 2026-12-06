/** The update offer: Reload saves every open compose before the new version takes over. */
import { act, render } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { UpdateNotice } from '@/components/update-notice'
import { NotifyContext, type NotifyInput } from '@eigenpost/ui/lib/notify'
import { useSaveBeforeUpdate, type SavedForUpdate } from '@/lib/update-drafts'

vi.mock('@/lib/sw-register', () => ({ useWaitingUpdate: vi.fn(), applyUpdate: vi.fn() }))

import { applyUpdate, useWaitingUpdate } from '@/lib/sw-register'

const REOPEN_KEY = 'imapio-reopen-drafts'

/** A screen holding composes, saving as `save` says. */
function Composes({ save }: { save: () => Promise<SavedForUpdate> }) {
  useSaveBeforeUpdate(save)
  return null
}

function renderNotice(save: () => Promise<SavedForUpdate>) {
  const notify = vi.fn((_input: NotifyInput) => () => {})
  render(
    <NotifyContext value={notify}>
      <Composes save={save} />
      <UpdateNotice />
    </NotifyContext>,
  )
  return notify
}

function lastNotice(notify: ReturnType<typeof renderNotice>): NotifyInput {
  const input = notify.mock.lastCall?.[0]
  if (input === undefined) throw new Error('nothing notified')
  return input
}

beforeEach(() => {
  vi.mocked(useWaitingUpdate).mockReset().mockReturnValue(true)
  vi.mocked(applyUpdate).mockReset()
  sessionStorage.clear()
})

afterEach(() => {
  sessionStorage.clear()
})

describe('UpdateNotice', () => {
  it('offers nothing with no update waiting', () => {
    vi.mocked(useWaitingUpdate).mockReturnValue(false)
    const notify = renderNotice(() => Promise.resolve({ saved: true, reopen: [] }))
    expect(notify).not.toHaveBeenCalled()
  })

  it('saves the drafts and names them for reopening before the update takes over', async () => {
    const order: string[] = []
    const save = vi.fn(() => {
      order.push('save')
      expect(applyUpdate).not.toHaveBeenCalled()
      return Promise.resolve<SavedForUpdate>({ saved: true, reopen: [41, 42] })
    })
    vi.mocked(applyUpdate).mockImplementation(() => {
      order.push('apply')
    })
    const notify = renderNotice(save)
    const offer = lastNotice(notify)
    expect(offer).toMatchObject({ tone: 'neutral', text: 'Update available', persistent: true })
    expect(offer.action?.label).toBe('Reload')

    await act(async () => {
      await offer.action?.onAction()
    })
    expect(order).toEqual(['save', 'apply'])
    expect(JSON.parse(sessionStorage.getItem(REOPEN_KEY) ?? 'null')).toEqual([41, 42])
  })

  it('a failed save cancels the update and says so, with Reload to try again', async () => {
    const save = vi.fn(() => Promise.resolve<SavedForUpdate>({ saved: false }))
    const notify = renderNotice(save)
    await act(async () => {
      await lastNotice(notify).action?.onAction()
    })
    expect(applyUpdate).not.toHaveBeenCalled()
    expect(sessionStorage.getItem(REOPEN_KEY)).toBeNull()
    const failure = lastNotice(notify)
    expect(failure).toMatchObject({ tone: 'danger', text: 'Draft not saved' })
    expect(failure.action?.label).toBe('Reload')

    save.mockResolvedValueOnce({ saved: true, reopen: [] })
    await act(async () => {
      await failure.action?.onAction()
    })
    expect(save).toHaveBeenCalledTimes(2)
    expect(applyUpdate).toHaveBeenCalledTimes(1)
  })

  it('offers it again when the tab comes back into view', () => {
    const notify = renderNotice(() => Promise.resolve({ saved: true, reopen: [] }))
    expect(notify).toHaveBeenCalledTimes(1)
    const visibility = vi.spyOn(document, 'visibilityState', 'get')
    visibility.mockReturnValue('hidden')
    act(() => {
      document.dispatchEvent(new Event('visibilitychange'))
    })
    expect(notify).toHaveBeenCalledTimes(1)
    visibility.mockReturnValue('visible')
    act(() => {
      document.dispatchEvent(new Event('visibilitychange'))
    })
    expect(notify).toHaveBeenCalledTimes(2)
    expect(lastNotice(notify).text).toBe('Update available')
    visibility.mockRestore()
  })
})
