/** Settings → Reading. */
import { cleanup, fireEvent, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it } from 'vitest'
import { ReadingSettingsSection } from '@/components/reading-settings-section'
import type { Preferences } from '@/lib/preferences'
import { fakeTrustedSenders, renderWithPreferences } from '@/test-utils/settings'
import { brand } from '@eigenpost/session/brand'

function renderSection(preferences: Preferences = {}) {
  return renderWithPreferences(<ReadingSettingsSection />, preferences)
}

/** A choice of two or three short ones: its segments, each with whether it is pressed. */
function choices(label: string) {
  return within(screen.getByRole('group', { name: label }))
    .getAllByRole('button')
    .map((button) => [button.textContent, button.getAttribute('aria-pressed')])
}

/** A choice of more, or longer, ones: a menu named by its row. */
function menu(label: string) {
  return screen.getByRole('combobox', { name: label })
}

const SWIPE_CHOICES = ['None', 'Archive', 'Delete', 'Read or unread', 'Flag']

describe('ReadingSettingsSection', () => {
  it('heads its groups in order', () => {
    renderSection()
    expect(screen.getAllByRole('heading', { level: 3 }).map((heading) => heading.textContent)).toEqual([
      'Message list',
      'Messages',
      'Remote images',
      'Trusted senders',
      'Moving and deleting',
    ])
  })

  it.each([
    ['Remote images', 'Load images from the web in every email, or ask each time. Trusted senders always load.'],
    ['Recipients', 'Show the full To and Cc list when a message opens.'],
    ['Plain-text font', 'Font for emails sent as plain text.'],
    ['Start in', `The folder ${brand.name} opens when you sign in. Last folder is remembered on this device.`],
  ])('describes %s', (label, description) => {
    renderSection()
    expect(screen.getByRole('group', { name: label })).toHaveAccessibleDescription(description)
  })

  it.each([
    ['Confirm before deleting', 'Ask before moving messages to Trash. Several messages: more than 20.'],
    ['Swipe left', 'What swiping a message to the left does on touch screens.'],
    ['Swipe right', 'What swiping a message to the right does on touch screens.'],
  ])('describes the %s menu', (label, description) => {
    renderSection()
    expect(menu(label)).toHaveAccessibleDescription(description)
  })

  it('shows each choice with the defaults pressed', () => {
    renderSection()
    expect(choices('Density')).toEqual([
      ['Comfortable', 'true'],
      ['Compact', 'false'],
    ])
    expect(choices('Reading pane')).toEqual([
      ['Right', 'true'],
      ['Off', 'false'],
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
    for (const label of ['Sender pictures', 'Preview line', 'Unread counts', 'Conversations']) {
      expect(screen.getByRole('switch', { name: label })).toBeChecked()
    }
    expect(menu('After archive or delete')).toHaveTextContent('Next message')
    expect(menu('Confirm before deleting')).toHaveTextContent('Several messages')
    expect(menu('Undo time')).toHaveTextContent('5 seconds')
    expect(menu('Swipe left')).toHaveTextContent('Archive')
    expect(menu('Swipe right')).toHaveTextContent('Read or unread')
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
    fireEvent.click(screen.getByRole('button', { name: 'Compact' }))
    expect(value.setPreference).toHaveBeenCalledWith('markRead', 'manual')
    expect(value.setPreference).toHaveBeenCalledWith('startFolder', 'last')
    expect(value.setPreference).toHaveBeenCalledWith('density', 'compact')
  })

  it('turns conversations off and on', () => {
    const value = renderSection({ conversations: false })
    const toggle = screen.getByRole('switch', { name: 'Conversations' })
    expect(toggle).not.toBeChecked()

    fireEvent.click(toggle)
    expect(value.setPreference).toHaveBeenCalledWith('conversations', true)
  })

  it('offers every swipe, and sets undo time as a number and each swipe side on its own', async () => {
    const user = userEvent.setup()
    const value = renderSection({ undoSeconds: 20 })
    expect(menu('Undo time')).toHaveTextContent('20 seconds')

    await user.click(menu('Undo time'))
    await user.click(await screen.findByRole('option', { name: '10 seconds' }))
    await user.click(menu('Swipe left'))
    expect((await screen.findAllByRole('option')).map((option) => option.textContent)).toEqual(SWIPE_CHOICES)
    await user.click(screen.getByRole('option', { name: 'Flag' }))

    await waitFor(() => expect(value.setPreference).toHaveBeenCalledWith('undoSeconds', 10))
    await waitFor(() => expect(value.setPreference).toHaveBeenCalledWith('swipeLeft', 'flag'))
  })

  it('disables Reset widths while the widths are the defaults', () => {
    renderSection({ theme: 'dark' })
    expect(screen.getByRole('button', { name: 'Reset widths' })).toBeDisabled()
  })

  it.each<Preferences>([{ sidebarWidth: 300 }, { listWidth: 500 }])('resets a saved width (%o)', (preferences) => {
    const value = renderSection(preferences)
    fireEvent.click(screen.getByRole('button', { name: 'Reset widths' }))
    expect(value.resetLayout).toHaveBeenCalledTimes(1)
  })

  it('lists the trusted senders in their own group, saying what they are', () => {
    renderWithPreferences(<ReadingSettingsSection />, {}, { trustedSenders: fakeTrustedSenders([{ address: 'bob@example.com', createdAt: '2026-01-02T00:00:00Z' }]) })
    const group = screen.getByRole('region', { name: 'Trusted senders' })
    expect(
      within(group).getByText('Senders whose remote images always load. Add one from a message\'s "Remote images hidden" bar.'),
    ).toBeInTheDocument()
    expect(within(group).getByText('bob@example.com')).toBeInTheDocument()
  })

  describe('Mark as read', () => {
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
