/** Settings → Reading (specs/020 R11; contracts/ui.md "Settings copy"). */
import { cleanup, fireEvent, render, screen, within } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { ReadingSettingsSection } from '@/components/reading-settings-section'
import { PreferencesContext, type PreferencesValue } from '@/context/preferences-context'
import type { Preferences } from '@/lib/preferences'
import { brand } from '@/lib/brand'

function renderSection(preferences: Preferences = {}) {
  const value: PreferencesValue = { preferences, setPreference: vi.fn(), resetLayout: vi.fn(), setFolderOrder: vi.fn(), setNotifyFolders: vi.fn(), setNotifyChoice: vi.fn() }
  render(
    <PreferencesContext value={value}>
      <ReadingSettingsSection />
    </PreferencesContext>,
  )
  return value
}

function choices(label: string) {
  return within(screen.getByRole('group', { name: label }))
    .getAllByRole('button')
    .map((button) => [button.textContent, button.getAttribute('aria-pressed')])
}

describe('ReadingSettingsSection', () => {
  it.each([
    ['Conversations', 'Group replies into conversations.'],
    ['Mark as read', "Mark a message read once it has shown this long, so skimming past doesn't. 0 is as soon as it opens."],
    ['After archive or delete', 'What opens after you move a message away.'],
    ['Remote images', 'Load images from the web in every email, or ask each time. Trusted senders always load.'],
    ['Recipients', 'Show the full To and Cc list when a message opens.'],
    ['Plain-text font', 'Font for emails sent as plain text.'],
    ['Start in', `The folder ${brand.name} opens when you sign in. Last folder is remembered on this device.`],
    ['Unread counts', 'Show how many unread messages each folder has.'],
  ])('describes %s', (label, description) => {
    renderSection()
    expect(screen.getByRole('group', { name: label })).toHaveAccessibleDescription(description)
  })

  it('shows each choice with the defaults pressed', () => {
    renderSection()
    expect(choices('Conversations')).toEqual([
      ['On', 'true'],
      ['Off', 'false'],
    ])
    expect(choices('After archive or delete')).toEqual([
      ['Next message', 'true'],
      ['Previous message', 'false'],
      ['Back to list', 'false'],
    ])
    expect(choices('Remote images')).toEqual([
      ['Ask', 'true'],
      ['Always show', 'false'],
    ])
    expect(choices('Recipients')).toEqual([
      ['Collapsed', 'true'],
      ['Expanded', 'false'],
    ])
    expect(choices('Plain-text font')).toEqual([
      ['Proportional', 'true'],
      ['Monospace', 'false'],
    ])
    expect(choices('Start in')).toEqual([
      ['Inbox', 'true'],
      ['Last folder', 'false'],
    ])
    expect(choices('Unread counts')).toEqual([
      ['On', 'true'],
      ['Off', 'false'],
    ])
  })

  it('shows "Monospace" in monospace', () => {
    renderSection()
    expect(screen.getByText('Monospace')).toHaveClass('font-mono')
    expect(screen.getByText('Proportional')).not.toHaveClass('font-mono')
  })

  it('presses stored values and sets a choice', () => {
    const value = renderSection({ markRead: 'open', recipientsExpanded: true })
    expect(screen.getByLabelText('After')).toHaveValue(0)
    expect(screen.getByRole('button', { name: 'Expanded' })).toHaveAttribute('aria-pressed', 'true')

    fireEvent.click(screen.getByRole('switch', { name: 'Mark as read automatically' }))
    fireEvent.click(screen.getByRole('button', { name: 'Last folder' }))
    expect(value.setPreference).toHaveBeenCalledWith('markRead', 'manual')
    expect(value.setPreference).toHaveBeenCalledWith('startFolder', 'last')
  })

  it('turns conversations off and on (specs/022)', () => {
    const value = renderSection({ conversations: false })
    const group = within(screen.getByRole('group', { name: 'Conversations' }))
    expect(group.getByRole('button', { name: 'Off' })).toHaveAttribute('aria-pressed', 'true')

    fireEvent.click(group.getByRole('button', { name: 'On' }))
    expect(value.setPreference).toHaveBeenCalledWith('conversations', true)
  })

  it('Off stores false', () => {
    const value = renderSection()
    fireEvent.click(within(screen.getByRole('group', { name: 'Conversations' })).getByRole('button', { name: 'Off' }))
    expect(value.setPreference).toHaveBeenCalledWith('conversations', false)
  })

  describe('Mark as read (specs/023 contracts/ui.md)', () => {
    const toggle = () => screen.getByRole('switch', { name: 'Mark as read automatically' })
    const seconds = () => screen.getByLabelText('After')

    it('by default is on, after 1 second', () => {
      renderSection()
      expect(toggle()).toBeChecked()
      expect(seconds()).toHaveValue(1)
      expect(screen.getByText('second')).toBeInTheDocument()
    })

    it('shows the stored seconds, in the plural', () => {
      renderSection({ markRead: 'delay', markReadSeconds: 12 })
      expect(seconds()).toHaveValue(12)
      expect(screen.getByText('seconds')).toBeInTheDocument()
    })

    it('off is manual: the switch is off and there is no number', () => {
      renderSection({ markRead: 'manual', markReadSeconds: 12 })
      expect(toggle()).not.toBeChecked()
      expect(screen.queryByLabelText('After')).not.toBeInTheDocument()
    })

    it('turning it off stores manual; turning it on stores delay', () => {
      const on = renderSection({ markRead: 'delay' })
      fireEvent.click(toggle())
      expect(on.setPreference).toHaveBeenCalledTimes(1)
      expect(on.setPreference).toHaveBeenCalledWith('markRead', 'manual')
      cleanup()

      const off = renderSection({ markRead: 'manual' })
      fireEvent.click(toggle())
      expect(off.setPreference).toHaveBeenCalledTimes(1)
      expect(off.setPreference).toHaveBeenCalledWith('markRead', 'delay')
    })

    it('typing saves nothing until blur: 61 never stores 6', () => {
      const prefs = renderSection({ markRead: 'delay', markReadSeconds: 5 })
      fireEvent.change(seconds(), { target: { value: '6' } })
      fireEvent.change(seconds(), { target: { value: '61' } })
      expect(prefs.setPreference).not.toHaveBeenCalled()
    })

    it('Enter commits and keeps the field', () => {
      const prefs = renderSection({ markRead: 'delay', markReadSeconds: 5 })
      fireEvent.change(seconds(), { target: { value: '7' } })
      fireEvent.keyDown(seconds(), { key: 'Enter' })
      expect(prefs.setPreference).toHaveBeenCalledWith('markReadSeconds', 7)
      expect(prefs.setPreference).toHaveBeenCalledWith('markRead', 'delay')
    })

    it('Enter on an invalid value keeps it, marked', () => {
      const prefs = renderSection({ markRead: 'delay', markReadSeconds: 5 })
      fireEvent.change(seconds(), { target: { value: '61' } })
      fireEvent.keyDown(seconds(), { key: 'Enter' })
      expect(prefs.setPreference).not.toHaveBeenCalled()
      expect(seconds()).toHaveDisplayValue('61')
      expect(seconds()).toHaveAttribute('aria-invalid', 'true')
    })

    it('an unchanged value saves nothing', () => {
      const prefs = renderSection({ markRead: 'delay', markReadSeconds: 5 })
      fireEvent.change(seconds(), { target: { value: '5' } })
      fireEvent.blur(seconds())
      expect(prefs.setPreference).not.toHaveBeenCalled()
    })

    it('the unit follows the draft and is in the field\'s name', () => {
      renderSection({ markRead: 'delay', markReadSeconds: 5 })
      expect(seconds()).toHaveAccessibleName('Mark as read After seconds')
      fireEvent.change(seconds(), { target: { value: '1' } })
      expect(seconds()).toHaveAccessibleName('Mark as read After second')
      fireEvent.change(seconds(), { target: { value: '' } })
      expect(seconds()).toHaveAccessibleName('Mark as read After seconds')
    })

    it.each([1, 7, 60])('%i sets markReadSeconds and delay', (value) => {
      const prefs = renderSection({ markRead: 'open' })
      fireEvent.change(seconds(), { target: { value: String(value) } })
      fireEvent.blur(seconds())
      expect(prefs.setPreference).toHaveBeenCalledTimes(2)
      expect(prefs.setPreference).toHaveBeenCalledWith('markReadSeconds', value)
      expect(prefs.setPreference).toHaveBeenCalledWith('markRead', 'delay')
    })

    it('0 sets open and leaves markReadSeconds', () => {
      const prefs = renderSection({ markRead: 'delay', markReadSeconds: 5 })
      fireEvent.change(seconds(), { target: { value: '0' } })
      fireEvent.blur(seconds())
      expect(prefs.setPreference).toHaveBeenCalledTimes(1)
      expect(prefs.setPreference).toHaveBeenCalledWith('markRead', 'open')
    })

    it.each(['', '61', '-1', '1.5'])('%j is not saved and reverts on blur', (value) => {
      const prefs = renderSection({ markRead: 'delay', markReadSeconds: 5 })

      fireEvent.change(seconds(), { target: { value } })
      expect(prefs.setPreference).not.toHaveBeenCalled()
      expect(seconds()).toHaveDisplayValue(value)
      expect(seconds()).toHaveAttribute('aria-invalid', 'true')

      fireEvent.blur(seconds())
      expect(prefs.setPreference).not.toHaveBeenCalled()
      expect(seconds()).toHaveValue(5)
      expect(seconds()).not.toHaveAttribute('aria-invalid')
    })
  })
})
