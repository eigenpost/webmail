/** Settings → Notifications (docs/api/preferences.md#notifications). */
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { NotificationSettingsSection } from '@/components/notification-settings-section'
import { PreferencesContext, type PreferencesValue } from '@/context/preferences-context'
import { ApiError } from '@/lib/api'
import type { AccountListItem, Folder } from '@eigenpost/api/types'
import { notifyFoldersKey, type Preferences } from '@/lib/preferences'

const accountsState = vi.hoisted(() => ({
  data: null as AccountListItem[] | null,
  error: null as Error | null,
  refetch: vi.fn(),
}))
const foldersState = vi.hoisted(() => ({
  byAccount: {} as Record<string, unknown[] | Error>,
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
vi.mock('@/hooks/use-folders', () => ({
  useFolders: (accountId: string) => {
    const entry = foldersState.byAccount[accountId]
    return {
      data: entry instanceof Error ? null : (entry ?? null),
      error: entry instanceof Error ? entry : null,
      refetch: foldersState.refetch,
    }
  },
}))

function folder(name: string, attributes: string[] = []): Folder {
  return { name, delimiter: '/', attributes, uidValidity: 1, exists: 0, unseen: 0, uidNext: 1 }
}

function account(id: string, address: string): AccountListItem {
  return { id, imapUsername: address, address, isPrimary: id === 'a1', credentialStatus: 'ok' }
}

const FOLDERS = [
  folder('INBOX'),
  folder('Work'),
  folder('Spam'),
  folder('Trash'),
  folder('Sent'),
  folder('Drafts'),
  folder('[Gmail]', ['\\Noselect']),
  folder('[Gmail]/All Mail', ['\\All']),
  folder('[Gmail]/Starred', ['\\Flagged']),
  folder('[Gmail]/Important', ['\\Important']),
  folder('Archive'),
]

let requestPermission: ReturnType<typeof vi.fn>

function stubPermission(permission: NotificationPermission, answer: NotificationPermission = permission) {
  const api = { permission, requestPermission: vi.fn(() => Promise.resolve(answer)) }
  requestPermission = api.requestPermission
  vi.stubGlobal('Notification', api)
}

function renderSection(preferences: Preferences = { notifications: true }) {
  const value: PreferencesValue = {
    preferences,
    setPreference: vi.fn(),
    resetLayout: vi.fn(),
    setFolderOrder: vi.fn(),
    setNotifyFolders: vi.fn(),
  }
  render(
    <PreferencesContext value={value}>
      <NotificationSettingsSection />
    </PreferencesContext>,
  )
  return value
}

function press(group: string, choice: string) {
  fireEvent.click(within(screen.getByRole('group', { name: group })).getByRole('button', { name: choice }))
}

function checkboxes(address: string) {
  return within(screen.getByRole('group', { name: address })).getAllByRole('checkbox')
}

describe('NotificationSettingsSection', () => {
  beforeEach(() => {
    accountsState.data = [account('a1', 'alice@example.org'), account('a2', 'bob@example.net')]
    accountsState.error = null
    accountsState.refetch = vi.fn()
    foldersState.byAccount = { a1: FOLDERS, a2: [folder('INBOX')] }
    foldersState.refetch = vi.fn()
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

  it('shows only the master switch while off', () => {
    renderSection({})
    expect(screen.getByRole('group', { name: 'New mail notifications' })).toBeInTheDocument()
    expect(screen.queryByText('All accounts')).not.toBeInTheDocument()
    expect(screen.queryByRole('group', { name: 'System notifications' })).not.toBeInTheDocument()
    expect(screen.queryByText('Folders')).not.toBeInTheDocument()
  })

  it('turning on with system notifications on asks the browser', async () => {
    stubPermission('default', 'granted')
    const value = renderSection({})
    await act(async () => press('New mail notifications', 'On'))
    expect(value.setPreference).toHaveBeenCalledWith('notifications', true)
    expect(requestPermission).toHaveBeenCalledTimes(1)
  })

  it('turning on with system notifications off does not ask', async () => {
    stubPermission('default')
    const value = renderSection({ notifySystem: false })
    await act(async () => press('New mail notifications', 'On'))
    expect(value.setPreference).toHaveBeenCalledWith('notifications', true)
    expect(requestPermission).not.toHaveBeenCalled()
  })

  it('turning system notifications on asks the browser; the banner never does', async () => {
    stubPermission('default')
    const value = renderSection({ notifications: true, notifySystem: false })
    await act(async () => press('In-app banner', 'On'))
    expect(value.setPreference).toHaveBeenCalledWith('notifyBanner', true)
    expect(requestPermission).not.toHaveBeenCalled()
    await act(async () => press('System notifications', 'On'))
    expect(value.setPreference).toHaveBeenCalledWith('notifySystem', true)
    expect(requestPermission).toHaveBeenCalledTimes(1)
  })

  it('shows Detail and Sound only while system notifications or the banner are on', () => {
    renderSection({ notifications: true, notifySystem: false, notifyBanner: false })
    expect(screen.queryByRole('group', { name: 'Detail' })).not.toBeInTheDocument()
    expect(screen.queryByRole('group', { name: 'Sound' })).not.toBeInTheDocument()
    cleanup()
    renderSection({ notifications: true, notifySystem: false, notifyBanner: true })
    expect(screen.getByRole('group', { name: 'Detail' })).toBeInTheDocument()
    expect(screen.getByRole('group', { name: 'Sound' })).toBeInTheDocument()
  })

  it('saves the detail and the sound', () => {
    const value = renderSection()
    press('Detail', 'Sender only')
    press('Sound', 'On')
    expect(value.setPreference).toHaveBeenCalledWith('notifyDetail', 'sender')
    expect(value.setPreference).toHaveBeenCalledWith('notifySound', true)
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
    expect(screen.queryByRole('status')).not.toBeInTheDocument()
  })

  it('Allow asks the browser', async () => {
    stubPermission('default', 'granted')
    renderSection()
    await act(async () => fireEvent.click(screen.getByRole('button', { name: 'Allow' })))
    expect(requestPermission).toHaveBeenCalledTimes(1)
  })

  it('lists each account by address with only the folders that can notify, Inbox ticked', () => {
    renderSection()
    const alice = within(screen.getByRole('group', { name: 'alice@example.org' }))
    const names = alice.getAllByRole('checkbox').map((box) => box.closest('label')?.textContent)
    expect(names).toEqual(['Inbox', 'Archive', 'Work'])
    expect(alice.getByRole('checkbox', { name: 'Inbox' })).toBeChecked()
    expect(alice.getByRole('checkbox', { name: 'Work' })).not.toBeChecked()
    expect(checkboxes('bob@example.net')).toHaveLength(1)
  })

  it('ticking a folder saves the Inbox with it', () => {
    const value = renderSection()
    const alice = within(screen.getByRole('group', { name: 'alice@example.org' }))
    fireEvent.click(alice.getByRole('checkbox', { name: 'Work' }))
    expect(value.setNotifyFolders).toHaveBeenCalledWith('a1', ['INBOX', 'Work'])
  })

  it('unticking down to the Inbox alone saves null; unticking the Inbox saves none', () => {
    const value = renderSection({ notifications: true, [notifyFoldersKey('a1')]: ['INBOX', 'Work'] })
    const alice = within(screen.getByRole('group', { name: 'alice@example.org' }))
    fireEvent.click(alice.getByRole('checkbox', { name: 'Work' }))
    expect(value.setNotifyFolders).toHaveBeenLastCalledWith('a1', null)
    fireEvent.click(alice.getByRole('checkbox', { name: 'Inbox' }))
    expect(value.setNotifyFolders).toHaveBeenLastCalledWith('a1', ['Work'])
    fireEvent.click(within(screen.getByRole('group', { name: 'bob@example.net' })).getByRole('checkbox', { name: 'Inbox' }))
    expect(value.setNotifyFolders).toHaveBeenLastCalledWith('a2', [])
  })

  it('disables more folders at 100', () => {
    const many = Array.from({ length: 101 }, (_, i) => folder(`F${String(i).padStart(3, '0')}`))
    foldersState.byAccount = { a1: many, a2: [folder('INBOX')] }
    renderSection({ notifications: true, [notifyFoldersKey('a1')]: many.slice(0, 100).map((f) => f.name) })
    const boxes = checkboxes('alice@example.org')
    expect(boxes.filter((box) => box.getAttribute('aria-disabled') === 'true')).toEqual([boxes[100]])
    expect(boxes[100]).not.toBeChecked()
    expect(boxes[0]).not.toHaveAttribute('aria-disabled', 'true')
  })

  it("says when folders couldn't load, and Retry fetches them again", () => {
    foldersState.byAccount = { a1: new Error('down'), a2: [folder('INBOX')] }
    renderSection()
    const alert = within(screen.getByRole('group', { name: 'alice@example.org' })).getByRole('alert')
    expect(alert).toHaveTextContent("Couldn't load folders")
    fireEvent.click(within(alert).getByRole('button', { name: 'Retry' }))
    expect(foldersState.refetch).toHaveBeenCalledTimes(1)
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
