/** Settings → Reading (specs/020 R11; contracts/ui.md "Settings copy"). */
import { fireEvent, render, screen, within } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { ReadingSettingsSection } from '@/components/reading-settings-section'
import { PreferencesContext, type PreferencesValue } from '@/context/preferences-context'
import type { Preferences } from '@/lib/preferences'
import { brand } from '@/lib/brand'

function renderSection(preferences: Preferences = {}) {
  const value: PreferencesValue = { preferences, setPreference: vi.fn(), resetLayout: vi.fn() }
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
    ['Mark as read', "When an opened message counts as read. After 3 seconds: skimming past doesn't mark it."],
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
    expect(choices('Mark as read')).toEqual([
      ['When opened', 'false'],
      ['After 3 seconds', 'true'],
      ['Manually', 'false'],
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
    expect(screen.getByRole('button', { name: 'When opened' })).toHaveAttribute('aria-pressed', 'true')
    expect(screen.getByRole('button', { name: 'Expanded' })).toHaveAttribute('aria-pressed', 'true')

    fireEvent.click(screen.getByRole('button', { name: 'Manually' }))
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
})
