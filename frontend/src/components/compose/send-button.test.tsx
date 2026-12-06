import { fireEvent, render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ReactElement } from 'react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { SendButton, type SendButtonProps } from '@/components/compose/send-button'
import { PreferencesContext, type PreferencesValue } from '@/context/preferences-context'

const TWENTY_FOUR_HOUR: PreferencesValue = {
  preferences: { clock: '24h' },
  setPreference: () => {},
  resetLayout: () => {},
  setFolderOrder: () => {},
  setNotifyFolders: () => {},
}

/** Wednesday 25 November 2026, 14:30 local. */
const WEDNESDAY = new Date(2026, 10, 25, 14, 30)
/** Sunday 29 November 2026, 20:00 local. */
const SUNDAY = new Date(2026, 10, 29, 20, 0)

function renderButton(now: Date, props: Partial<SendButtonProps> = {}) {
  vi.useFakeTimers({ toFake: ['Date'] })
  vi.setSystemTime(now)
  const onSchedule = vi.fn()
  const ui: ReactElement = (
    <PreferencesContext.Provider value={TWENTY_FOUR_HOUR}>
      <form id="compose" />
      <SendButton formId="compose" busy={null} disabled={false} onSchedule={onSchedule} {...props} />
    </PreferencesContext.Provider>
  )
  render(ui)
  return { onSchedule, user: userEvent.setup() }
}

async function openMenu(user: ReturnType<typeof userEvent.setup>) {
  await user.click(screen.getByRole('button', { name: 'Schedule' }))
  return screen.findByRole('menu')
}

afterEach(() => {
  vi.useRealTimers()
})

describe('SendButton', () => {
  it('names what is in flight', () => {
    renderButton(WEDNESDAY, { busy: 'scheduling', disabled: true })
    expect(screen.getByRole('button', { name: 'Scheduling…' })).toBeDisabled()
    expect(screen.getByRole('button', { name: 'Schedule' })).toBeDisabled()
  })

  it('offers tomorrow and Monday morning with their times, then the picker', async () => {
    const { user } = renderButton(WEDNESDAY)
    const menu = await openMenu(user)
    const items = within(menu).getAllByRole('menuitem')
    expect(items.map((item) => item.textContent)).toEqual([
      'Tomorrow morningTomorrow 08:00',
      'Monday morningMon 08:00',
      'Pick date and time…',
    ])
  })

  it('schedules for 08:00 tomorrow', async () => {
    const { user, onSchedule } = renderButton(WEDNESDAY)
    await openMenu(user)
    await user.click(screen.getByRole('menuitem', { name: /Tomorrow morning/ }))
    expect(onSchedule).toHaveBeenCalledTimes(1)
    expect(onSchedule.mock.calls[0][0]).toEqual(new Date(2026, 10, 26, 8))
  })

  it('schedules for 08:00 on Monday', async () => {
    const { user, onSchedule } = renderButton(WEDNESDAY)
    await openMenu(user)
    await user.click(screen.getByRole('menuitem', { name: /Monday morning/ }))
    expect(onSchedule.mock.calls[0][0]).toEqual(new Date(2026, 10, 30, 8))
  })

  it('drops Monday morning on a Sunday, when it is tomorrow', async () => {
    const { user } = renderButton(SUNDAY)
    const menu = await openMenu(user)
    const items = within(menu).getAllByRole('menuitem')
    expect(items.map((item) => item.textContent)).toEqual(['Tomorrow morningTomorrow 08:00', 'Pick date and time…'])
  })

  it('shows every choice unavailable with the reason, and schedules nothing', async () => {
    const { user, onSchedule } = renderButton(WEDNESDAY, { scheduleUnavailable: 'Offline' })
    const menu = await openMenu(user)
    const items = within(menu).getAllByRole('menuitem')
    expect(items).toHaveLength(3)
    for (const item of items) {
      expect(item).toHaveAttribute('aria-disabled', 'true')
      expect(item).toHaveAttribute('aria-description', 'Offline')
      expect(item).toHaveTextContent('Offline')
    }
    await user.click(items[0])
    await user.click(items[2])
    expect(onSchedule).not.toHaveBeenCalled()
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  })

  describe('the picker', () => {
    async function openPicker() {
      const result = renderButton(WEDNESDAY)
      await openMenu(result.user)
      await result.user.click(screen.getByRole('menuitem', { name: 'Pick date and time…' }))
      const dialog = await screen.findByRole('dialog', { name: 'Schedule send' })
      return { ...result, dialog }
    }

    it('starts on the next whole hour, ready to schedule', async () => {
      const { dialog, user, onSchedule } = await openPicker()
      expect(within(dialog).getByLabelText('Date')).toHaveValue('2026-11-25')
      expect(within(dialog).getByLabelText('Hour')).toHaveValue('15')
      expect(within(dialog).getByLabelText('Minute')).toHaveValue('00')
      const confirm = within(dialog).getByRole('button', { name: 'Schedule' })
      expect(confirm).toBeEnabled()
      await user.click(confirm)
      expect(onSchedule.mock.calls[0][0]).toEqual(new Date(2026, 10, 25, 15, 0))
      expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    })

    it('keeps Schedule off until the time is at least a minute ahead', async () => {
      const { dialog } = await openPicker()
      const confirm = within(dialog).getByRole('button', { name: 'Schedule' })
      const hour = within(dialog).getByLabelText('Hour')
      const minute = within(dialog).getByLabelText('Minute')

      fireEvent.change(hour, { target: { value: '14' } })
      fireEvent.change(minute, { target: { value: '30' } })
      expect(confirm).toBeDisabled()
      fireEvent.change(minute, { target: { value: '00' } })
      expect(confirm).toBeDisabled()
      fireEvent.change(minute, { target: { value: '31' } })
      expect(confirm).toBeEnabled()
    })

    it('keeps Schedule off for a time that is not one', async () => {
      const { dialog } = await openPicker()
      const confirm = within(dialog).getByRole('button', { name: 'Schedule' })
      fireEvent.change(within(dialog).getByLabelText('Hour'), { target: { value: '24' } })
      expect(confirm).toBeDisabled()
      fireEvent.change(within(dialog).getByLabelText('Hour'), { target: { value: '' } })
      expect(confirm).toBeDisabled()
      fireEvent.change(within(dialog).getByLabelText('Hour'), { target: { value: '9' } })
      fireEvent.change(within(dialog).getByLabelText('Minute'), { target: { value: '60' } })
      expect(confirm).toBeDisabled()
    })

    it('keeps Schedule off more than a year ahead', async () => {
      const { dialog } = await openPicker()
      const confirm = within(dialog).getByRole('button', { name: 'Schedule' })
      const day = within(dialog).getByLabelText('Date')
      fireEvent.change(within(dialog).getByLabelText('Hour'), { target: { value: '14' } })
      fireEvent.change(within(dialog).getByLabelText('Minute'), { target: { value: '30' } })
      fireEvent.change(day, { target: { value: '2027-11-25' } })
      expect(confirm).toBeEnabled()
      fireEvent.change(within(dialog).getByLabelText('Minute'), { target: { value: '31' } })
      expect(confirm).toBeDisabled()
      fireEvent.change(day, { target: { value: '2027-11-26' } })
      fireEvent.change(within(dialog).getByLabelText('Minute'), { target: { value: '00' } })
      expect(confirm).toBeDisabled()
    })

    it('schedules the chosen day and time', async () => {
      const { dialog, user, onSchedule } = await openPicker()
      fireEvent.change(within(dialog).getByLabelText('Date'), { target: { value: '2026-12-24' } })
      fireEvent.change(within(dialog).getByLabelText('Hour'), { target: { value: '07' } })
      fireEvent.change(within(dialog).getByLabelText('Minute'), { target: { value: '45' } })
      await user.click(within(dialog).getByRole('button', { name: 'Schedule' }))
      expect(onSchedule).toHaveBeenCalledTimes(1)
      expect(onSchedule.mock.calls[0][0]).toEqual(new Date(2026, 11, 24, 7, 45))
    })
  })

  describe('Send and archive', () => {
    it('is not offered outside a conversation', async () => {
      const { user } = renderButton(WEDNESDAY)
      const menu = await openMenu(user)
      expect(within(menu).queryByRole('menuitem', { name: 'Send and archive' })).not.toBeInTheDocument()
    })

    it('comes first in the menu, now named Send options, and runs once chosen', async () => {
      const onSendAndArchive = vi.fn()
      const { user, onSchedule } = renderButton(WEDNESDAY, { onSendAndArchive })
      expect(screen.queryByRole('button', { name: 'Schedule' })).not.toBeInTheDocument()
      await user.click(screen.getByRole('button', { name: 'Send options' }))
      const menu = await screen.findByRole('menu')

      const items = within(menu).getAllByRole('menuitem')
      expect(items[0]).toHaveTextContent('Send and archive')
      await user.click(items[0])
      expect(onSendAndArchive).toHaveBeenCalledTimes(1)
      expect(onSchedule).not.toHaveBeenCalled()
    })

    it('is unavailable for the same reason as a later time', async () => {
      const onSendAndArchive = vi.fn()
      const { user } = renderButton(WEDNESDAY, { onSendAndArchive, scheduleUnavailable: 'Offline' })
      await user.click(screen.getByRole('button', { name: 'Send options' }))
      const item = await screen.findByRole('menuitem', { name: /Send and archive/ })
      expect(item).toHaveAttribute('aria-disabled', 'true')
      expect(item).toHaveAttribute('aria-description', 'Offline')
      await user.click(item)
      expect(onSendAndArchive).not.toHaveBeenCalled()
    })
  })
})
