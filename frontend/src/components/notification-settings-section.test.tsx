/** Settings → Notifications (docs/api/preferences.md#notifications). */
import { act, cleanup, fireEvent, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { NotificationSettingsSection } from '@/components/notification-settings-section'
import { ApiError } from '@/lib/api'
import type { AccountListItem } from '@eigenpost/api/types'
import { notifyFoldersKey, type Preferences } from '@/lib/preferences'
import { renderWithPreferences } from '@/test-utils/settings'

const accountsState = vi.hoisted(() => ({
  data: null as AccountListItem[] | null,
  error: null as Error | null,
  refetch: vi.fn(),
}))

vi.mock('@/hooks/use-accounts', () => ({
  useAccounts: () => ({ data: accountsState.data, error: accountsState.error, loading: false, refetch: accountsState.refetch }),
}))
const notify = vi.hoisted(() => vi.fn())
const push = vi.hoisted(() => ({
  state: 'off' as 'on' | 'off' | 'unavailable',
  reason: undefined as string | undefined,
  busy: false,
  turnOn: vi.fn<() => Promise<void>>(),
  turnOff: vi.fn<() => Promise<void>>(),
}))

vi.mock('@eigenpost/ui/lib/notify', async () => ({
  ...(await vi.importActual<typeof import('@eigenpost/ui/lib/notify')>('@eigenpost/ui/lib/notify')),
  useNotify: () => notify,
}))
vi.mock('@/lib/push', () => ({
  usePushDevice: () => ({
    state: push.state,
    reason: push.reason,
    busy: push.busy,
    turnOn: push.turnOn,
    turnOff: push.turnOff,
  }),
}))
function account(id: string, address: string): AccountListItem {
  return { id, imapUsername: address, address, isPrimary: id === 'a1', credentialStatus: 'ok' }
}

let requestPermission: ReturnType<typeof vi.fn>

function stubPermission(permission: NotificationPermission, answer: NotificationPermission = permission) {
  const api = { permission, requestPermission: vi.fn(() => Promise.resolve(answer)) }
  requestPermission = api.requestPermission
  vi.stubGlobal('Notification', api)
}

function renderSection(preferences: Preferences = { notifications: true }) {
  return renderWithPreferences(<NotificationSettingsSection />, preferences)
}

function toggle(name: string) {
  return screen.getByRole('switch', { name })
}

/** Off either way a control here is turned off: natively, or kept focusable with `aria-disabled`. */
function isOff(element: HTMLElement): boolean {
  return element.hasAttribute('disabled') || element.getAttribute('aria-disabled') === 'true'
}

describe('NotificationSettingsSection', () => {
  beforeEach(() => {
    accountsState.data = [account('a1', 'alice@example.org'), account('a2', 'bob@example.net')]
    accountsState.error = null
    accountsState.refetch = vi.fn()
    stubPermission('granted')
    notify.mockReset()
    push.state = 'off'
    push.reason = undefined
    push.busy = false
    push.turnOn = vi.fn(() => Promise.resolve())
    push.turnOff = vi.fn(() => Promise.resolve())
  })

  afterEach(() => {
    vi.unstubAllGlobals()
    vi.restoreAllMocks()
  })

  it('heads its groups in order', () => {
    renderSection()
    expect(screen.getAllByRole('heading', { level: 3 }).map((heading) => heading.textContent)).toEqual([
      'This device',
      'All accounts',
      'How new mail shows',
      'Folders that notify',
    ])
  })

  it('with New mail off, keeps how new mail shows in view, disabled, and says why', () => {
    renderSection({})
    expect(toggle('New mail notifications')).not.toBeChecked()

    const group = screen.getByRole('region', { name: 'How new mail shows' })
    expect(within(group).getByText('Turn on new mail notifications first')).toBeInTheDocument()
    for (const name of ['System notifications', 'In-app banner', 'Sound']) {
      const control = within(group).getByRole('switch', { name })
      expect(isOff(control)).toBe(true)
      expect(control).not.toBeChecked()
    }
    expect(within(group).getByRole('combobox', { name: 'Detail' })).toBeDisabled()
  })

  it('with New mail on, says nothing about it and lets each be changed', () => {
    renderSection()
    expect(screen.queryByText('Turn on new mail notifications first')).not.toBeInTheDocument()
    expect(isOff(toggle('System notifications'))).toBe(false)
    expect(isOff(toggle('In-app banner'))).toBe(false)
    expect(isOff(toggle('Sound'))).toBe(false)
    expect(screen.getByRole('combobox', { name: 'Detail' })).toBeEnabled()
  })

  it('turning on with system notifications on asks the browser', async () => {
    stubPermission('default', 'granted')
    const value = renderSection({})
    await act(async () => fireEvent.click(toggle('New mail notifications')))
    expect(value.setPreference).toHaveBeenCalledWith('notifications', true)
    expect(requestPermission).toHaveBeenCalledTimes(1)
  })

  it('turning on with system notifications off does not ask', async () => {
    stubPermission('default')
    const value = renderSection({ notifySystem: false })
    await act(async () => fireEvent.click(toggle('New mail notifications')))
    expect(value.setPreference).toHaveBeenCalledWith('notifications', true)
    expect(requestPermission).not.toHaveBeenCalled()
  })

  it('turning system notifications on asks the browser; the banner never does', async () => {
    stubPermission('default')
    const value = renderSection({ notifications: true, notifySystem: false, notifyBanner: false })
    await act(async () => fireEvent.click(toggle('In-app banner')))
    expect(value.setPreference).toHaveBeenCalledWith('notifyBanner', true)
    expect(requestPermission).not.toHaveBeenCalled()
    await act(async () => fireEvent.click(toggle('System notifications')))
    expect(value.setPreference).toHaveBeenCalledWith('notifySystem', true)
    expect(requestPermission).toHaveBeenCalledTimes(1)
  })

  it('disables Detail and Sound, with the reason, while neither system notifications nor the banner are on', () => {
    renderSection({ notifications: true, notifySystem: false, notifyBanner: false })
    expect(screen.getByRole('combobox', { name: 'Detail' })).toBeDisabled()
    expect(isOff(toggle('Sound'))).toBe(true)
    expect(screen.getAllByText('Turn on system notifications or the in-app banner first')).toHaveLength(2)
    cleanup()

    renderSection({ notifications: true, notifySystem: false, notifyBanner: true })
    expect(screen.getByRole('combobox', { name: 'Detail' })).toBeEnabled()
    expect(isOff(toggle('Sound'))).toBe(false)
    expect(screen.queryByText('Turn on system notifications or the in-app banner first')).not.toBeInTheDocument()
  })

  it('saves the detail and the sound', async () => {
    const user = userEvent.setup()
    const value = renderSection()
    fireEvent.click(toggle('Sound'))
    await user.click(screen.getByRole('combobox', { name: 'Detail' }))
    await user.click(await screen.findByRole('option', { name: 'Sender only' }))
    expect(value.setPreference).toHaveBeenCalledWith('notifySound', true)
    await waitFor(() => expect(value.setPreference).toHaveBeenCalledWith('notifyDetail', 'sender'))
  })

  it.each<[NotificationPermission | 'unsupported', string]>([
    ['denied', "Blocked. Allow them in this site's settings, beside the address bar."],
    ['default', 'Not allowed in this browser'],
    ['unsupported', 'Not supported by this browser'],
  ])('says when the browser permission is %s', (permission, line) => {
    if (permission === 'unsupported') vi.unstubAllGlobals()
    else stubPermission(permission)
    renderSection()
    expect(screen.getByRole('status')).toHaveTextContent(line)
  })

  it('says nothing about the permission while system notifications are off', () => {
    stubPermission('denied')
    renderSection({ notifications: true, notifySystem: false })
    expect(screen.getByRole('status')).not.toHaveTextContent('Blocked')
  })

  it('Allow asks the browser', async () => {
    stubPermission('default', 'granted')
    renderSection()
    await act(async () => fireEvent.click(screen.getByRole('button', { name: 'Allow' })))
    expect(requestPermission).toHaveBeenCalledTimes(1)
  })

  it("leads to each account's folders that notify, saying which", () => {
    renderSection({ notifications: true, [notifyFoldersKey('a2')]: ['INBOX', 'Work'] })
    const alice = screen.getByRole('link', { name: /^alice@example\.org/ })
    expect(alice).toHaveAttribute('href', '/settings/accounts/a1/notifications')
    expect(alice).toHaveTextContent('Inbox')
    expect(screen.getByRole('link', { name: /^bob@example\.net/ })).toHaveTextContent('2 folders')
  })

  it('says notifications are off on each account while New mail is off', () => {
    renderSection({})
    expect(screen.getByRole('link', { name: /^alice@example\.org/ })).toHaveTextContent('Notifications off')
  })

  it("says when accounts couldn't load, and Retry fetches them again", () => {
    accountsState.data = null
    accountsState.error = new Error('down')
    renderSection()
    const alert = screen.getByRole('alert')
    expect(alert).toHaveTextContent("Couldn't load accounts")
    fireEvent.click(within(alert).getByRole('button', { name: 'Retry' }))
    expect(accountsState.refetch).toHaveBeenCalledTimes(1)
  })

  describe('Notify on this device', () => {
    function deviceSwitch() {
      return screen.getByRole('switch', { name: 'Notify on this device' })
    }

    it('turns on from off', async () => {
      renderSection({})
      expect(deviceSwitch()).not.toBeChecked()
      await act(async () => fireEvent.click(deviceSwitch()))
      expect(push.turnOn).toHaveBeenCalledTimes(1)
      expect(push.turnOff).not.toHaveBeenCalled()
    })

    it('turns off from on', async () => {
      push.state = 'on'
      renderSection({})
      expect(deviceSwitch()).toBeChecked()
      await act(async () => fireEvent.click(deviceSwitch()))
      expect(push.turnOff).toHaveBeenCalledTimes(1)
      expect(push.turnOn).not.toHaveBeenCalled()
    })

    it('is unavailable with the reason written under it', async () => {
      push.state = 'unavailable'
      push.reason = 'Add Eigenpost to your home screen first'
      renderSection({})
      expect(deviceSwitch()).toHaveAttribute('aria-disabled', 'true')
      expect(screen.getByText('Add Eigenpost to your home screen first')).toBeInTheDocument()
      await act(async () => fireEvent.click(deviceSwitch()))
      expect(push.turnOn).not.toHaveBeenCalled()
    })

    it('waits, with no reason, while the first check runs and while busy', () => {
      push.state = 'unavailable'
      renderSection({})
      expect(deviceSwitch()).toHaveAttribute('data-disabled')
      cleanup()
      push.state = 'off'
      push.busy = true
      renderSection({})
      expect(deviceSwitch()).toHaveAttribute('data-disabled')
    })

    it("shows the server's message when turning on fails", async () => {
      vi.spyOn(console, 'warn').mockImplementation(() => {})
      push.turnOn = vi.fn(() =>
        Promise.reject(new ApiError({ status: 409, code: 'push_disabled', message: 'Push is turned off' })),
      )
      renderSection({})
      await act(async () => fireEvent.click(deviceSwitch()))
      expect(notify).toHaveBeenCalledWith({ tone: 'danger', text: 'Push is turned off' })
    })

    it('shows a fallback when turning off fails', async () => {
      vi.spyOn(console, 'warn').mockImplementation(() => {})
      push.state = 'on'
      push.turnOff = vi.fn(() => Promise.reject(new Error('offline')))
      renderSection({})
      await act(async () => fireEvent.click(deviceSwitch()))
      expect(notify).toHaveBeenCalledWith({ tone: 'danger', text: "Couldn't turn off notifications on this device" })
    })
  })
})
