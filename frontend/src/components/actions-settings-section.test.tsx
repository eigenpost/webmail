/** Settings → Actions (specs/020 R11; contracts/ui.md "Settings copy"). */
import { fireEvent, render, screen, within } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { ActionsSettingsSection } from '@/components/actions-settings-section'
import { PreferencesContext, type PreferencesValue } from '@/context/preferences-context'
import type { Preferences } from '@/lib/preferences'

function renderSection(preferences: Preferences = {}) {
  const value: PreferencesValue = { preferences, setPreference: vi.fn(), resetLayout: vi.fn(), setFolderOrder: vi.fn(), setNotifyFolders: vi.fn(), setNotifyChoice: vi.fn() }
  render(
    <PreferencesContext value={value}>
      <ActionsSettingsSection />
    </PreferencesContext>,
  )
  return value
}

function choices(label: string) {
  return within(screen.getByRole('group', { name: label }))
    .getAllByRole('button')
    .map((button) => [button.textContent, button.getAttribute('aria-pressed')])
}

const SWIPE_CHOICES = ['None', 'Archive', 'Delete', 'Read or unread', 'Flag']

describe('ActionsSettingsSection', () => {
  it.each([
    ['Confirm before deleting', 'Ask before moving messages to Trash. Several messages: more than 20.'],
    ['Undo time', 'How long you can undo a move or delete.'],
    ['Swipe left', 'What swiping a message to the left does on touch screens.'],
    ['Swipe right', 'What swiping a message to the right does on touch screens.'],
    ['Keyboard shortcuts', 'Single-key shortcuts like C and R. Shift + / lists them all.'],
  ])('describes %s', (label, description) => {
    renderSection()
    expect(screen.getByRole('group', { name: label })).toHaveAccessibleDescription(description)
  })

  it('shows each choice with the defaults pressed', () => {
    renderSection()
    expect(choices('Confirm before deleting')).toEqual([
      ['Always', 'false'],
      ['Several messages', 'true'],
      ['Never', 'false'],
    ])
    expect(choices('Undo time')).toEqual([
      ['5 seconds', 'true'],
      ['10 seconds', 'false'],
      ['20 seconds', 'false'],
    ])
    expect(choices('Swipe left')).toEqual(SWIPE_CHOICES.map((label) => [label, String(label === 'Archive')]))
    expect(choices('Swipe right')).toEqual(SWIPE_CHOICES.map((label) => [label, String(label === 'Read or unread')]))
    expect(choices('Keyboard shortcuts')).toEqual([
      ['On', 'true'],
      ['Off', 'false'],
    ])
  })

  it('sets undo time as a number and each swipe side on its own', () => {
    const value = renderSection({ undoSeconds: 20 })
    expect(screen.getByRole('button', { name: '20 seconds' })).toHaveAttribute('aria-pressed', 'true')

    fireEvent.click(screen.getByRole('button', { name: '10 seconds' }))
    fireEvent.click(within(screen.getByRole('group', { name: 'Swipe left' })).getByRole('button', { name: 'Flag' }))
    fireEvent.click(within(screen.getByRole('group', { name: 'Swipe right' })).getByRole('button', { name: 'None' }))
    fireEvent.click(within(screen.getByRole('group', { name: 'Keyboard shortcuts' })).getByRole('button', { name: 'Off' }))

    expect(value.setPreference).toHaveBeenCalledWith('undoSeconds', 10)
    expect(value.setPreference).toHaveBeenCalledWith('swipeLeft', 'flag')
    expect(value.setPreference).toHaveBeenCalledWith('swipeRight', 'none')
    expect(value.setPreference).toHaveBeenCalledWith('shortcuts', false)
  })
})
