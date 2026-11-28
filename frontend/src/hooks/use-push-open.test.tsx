/** Opening what a tapped push notification points at: stored by the worker, or posted to this window. */
import { act, cleanup, render, screen, waitFor } from '@testing-library/react'
import { MemoryRouter, Route, Routes, useLocation } from 'react-router'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { usePushOpen } from '@/hooks/use-push-open'
import { registerMailOpener } from '@/lib/mail-opener'
import type { PushTarget } from '@/lib/push-target'

const mocks = vi.hoisted(() => ({
  activeAccountId: 'a1' as string | null,
  setActiveAccountId: vi.fn(),
  syncPushDevice: vi.fn(() => Promise.resolve()),
  takePushTarget: vi.fn<() => Promise<PushTarget | null>>(),
}))

vi.mock('@/hooks/use-session', () => ({
  useSession: () => ({ activeAccountId: mocks.activeAccountId, setActiveAccountId: mocks.setActiveAccountId }),
}))
vi.mock('@/lib/push', () => ({ syncPushDevice: mocks.syncPushDevice }))
vi.mock('@/lib/push-target', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/push-target')>()),
  takePushTarget: mocks.takePushTarget,
}))

const MESSAGE: PushTarget = { accountId: 'a2', folder: 'Work', uid: 42, uidValidity: 7 }
const FOLDER: PushTarget = { accountId: 'a2', folder: 'Work' }

let worker: EventTarget

function Harness() {
  usePushOpen('u1')
  const location = useLocation()
  return <output aria-label="location">{location.pathname}</output>
}

function renderOpen() {
  return render(
    <MemoryRouter initialEntries={['/settings']}>
      <Routes>
        <Route path="*" element={<Harness />} />
      </Routes>
    </MemoryRouter>,
  )
}

function location() {
  return screen.getByRole('status', { name: 'location' }).textContent
}

describe('usePushOpen', () => {
  beforeEach(() => {
    mocks.activeAccountId = 'a1'
    mocks.setActiveAccountId.mockReset()
    mocks.syncPushDevice.mockClear()
    mocks.takePushTarget.mockReset().mockResolvedValue(null)
    worker = new EventTarget()
    Object.defineProperty(navigator, 'serviceWorker', { configurable: true, value: worker })
    vi.stubGlobal('indexedDB', {})
  })

  afterEach(() => {
    // Unmounted first: the hook stops listening on the worker container removed below.
    cleanup()
    vi.unstubAllGlobals()
    vi.restoreAllMocks()
    Reflect.deleteProperty(navigator, 'serviceWorker')
  })

  it('sends the subscription again on start', () => {
    renderOpen()
    expect(mocks.syncPushDevice).toHaveBeenCalledTimes(1)
  })

  it('switches account and opens a stored message', async () => {
    mocks.takePushTarget.mockResolvedValueOnce(MESSAGE)
    renderOpen()
    await waitFor(() => expect(location()).toBe('/mail/Work/42'))
    expect(mocks.setActiveAccountId).toHaveBeenCalledWith('a2')
  })

  it('switches account and opens a stored folder', async () => {
    mocks.takePushTarget.mockResolvedValueOnce(FOLDER)
    renderOpen()
    await waitFor(() => expect(location()).toBe('/mail/Work'))
    expect(mocks.setActiveAccountId).toHaveBeenCalledWith('a2')
  })

  it('hands the target to the mail screen when it is mounted', async () => {
    const opener = vi.fn()
    const unregister = registerMailOpener(opener)
    mocks.takePushTarget.mockResolvedValueOnce(MESSAGE)
    renderOpen()
    await waitFor(() => expect(opener).toHaveBeenCalledWith(MESSAGE))
    expect(mocks.setActiveAccountId).not.toHaveBeenCalled()
    expect(location()).toBe('/settings')
    unregister()
  })

  it('waits for the accounts before opening', async () => {
    mocks.activeAccountId = null
    mocks.takePushTarget.mockResolvedValue(MESSAGE)
    renderOpen()
    await act(async () => {
      await Promise.resolve()
    })
    expect(mocks.takePushTarget).not.toHaveBeenCalled()
    expect(location()).toBe('/settings')
  })

  describe("the worker's open message", () => {
    async function post(data: unknown) {
      await act(async () => {
        worker.dispatchEvent(new MessageEvent('message', { data }))
        await Promise.resolve()
      })
    }

    it('takes the stored target first', async () => {
      renderOpen()
      await waitFor(() => expect(mocks.takePushTarget).toHaveBeenCalledTimes(1))
      mocks.takePushTarget.mockResolvedValueOnce(FOLDER)
      await post({ type: 'open', target: MESSAGE })
      await waitFor(() => expect(location()).toBe('/mail/Work'))
      expect(mocks.takePushTarget).toHaveBeenCalledTimes(2)
    })

    it("opens the message's target when nothing is stored", async () => {
      renderOpen()
      await waitFor(() => expect(mocks.takePushTarget).toHaveBeenCalledTimes(1))
      await post({ type: 'open', target: MESSAGE })
      await waitFor(() => expect(location()).toBe('/mail/Work/42'))
      expect(mocks.setActiveAccountId).toHaveBeenCalledWith('a2')
    })

    it("opens the message's target when the store can't be read", async () => {
      vi.spyOn(console, 'warn').mockImplementation(() => {})
      renderOpen()
      await waitFor(() => expect(mocks.takePushTarget).toHaveBeenCalledTimes(1))
      mocks.takePushTarget.mockRejectedValueOnce(new Error('blocked'))
      await post({ type: 'open', target: FOLDER })
      await waitFor(() => expect(location()).toBe('/mail/Work'))
    })

    it('ignores other messages', async () => {
      renderOpen()
      await waitFor(() => expect(mocks.takePushTarget).toHaveBeenCalledTimes(1))
      await post({ type: 'update' })
      await post('open')
      expect(mocks.takePushTarget).toHaveBeenCalledTimes(1)
      expect(location()).toBe('/settings')
    })

    it('stops listening on unmount', async () => {
      const { unmount } = renderOpen()
      await waitFor(() => expect(mocks.takePushTarget).toHaveBeenCalledTimes(1))
      unmount()
      await post({ type: 'open', target: MESSAGE })
      expect(mocks.takePushTarget).toHaveBeenCalledTimes(1)
    })
  })
})
