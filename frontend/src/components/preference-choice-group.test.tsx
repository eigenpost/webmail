/** `PreferenceChoiceGroup` (specs/020 R7, R11): one preference as pressed toggle buttons. */
import { fireEvent, render, screen } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { PreferenceChoiceGroup } from '@/components/preference-choice-group'
import { PreferencesContext, type PreferencesValue } from '@/context/preferences-context'
import { ON_OFF } from '@/lib/preference-choices'
import type { Preferences } from '@/lib/preferences'

function renderGroup(preferences: Preferences, ui: React.ReactNode) {
  const value: PreferencesValue = { preferences, setPreference: vi.fn(), resetLayout: vi.fn() }
  render(<PreferencesContext value={value}>{ui}</PreferencesContext>)
  return value
}

const THEMES = [
  { value: 'light', label: 'Light' },
  { value: 'dark', label: 'Dark' },
  { value: 'system', label: 'System' },
] as const

describe('PreferenceChoiceGroup', () => {
  it('is a group named by its label and described by its description', () => {
    renderGroup({}, <PreferenceChoiceGroup field="theme" label="Theme" description="Pick one." choices={THEMES} />)

    const group = screen.getByRole('group', { name: 'Theme' })
    expect(group).toHaveAccessibleDescription('Pick one.')
  })

  it('has no description without one', () => {
    renderGroup({}, <PreferenceChoiceGroup field="theme" label="Theme" choices={THEMES} />)

    expect(screen.getByRole('group', { name: 'Theme' })).not.toHaveAttribute('aria-describedby')
  })

  it('presses the default when the field is absent', () => {
    renderGroup({}, <PreferenceChoiceGroup field="theme" label="Theme" choices={THEMES} />)

    expect(screen.getByRole('button', { name: 'System' })).toHaveAttribute('aria-pressed', 'true')
    expect(screen.getByRole('button', { name: 'Light' })).toHaveAttribute('aria-pressed', 'false')
  })

  it('presses the stored value and sets a choice on click', () => {
    const value = renderGroup(
      { theme: 'dark' },
      <PreferenceChoiceGroup field="theme" label="Theme" choices={THEMES} />,
    )
    expect(screen.getByRole('button', { name: 'Dark' })).toHaveAttribute('aria-pressed', 'true')

    fireEvent.click(screen.getByRole('button', { name: 'Light' }))
    expect(value.setPreference).toHaveBeenCalledWith('theme', 'light')
  })

  it('handles booleans with On and Off', () => {
    const value = renderGroup(
      { senderPictures: false },
      <PreferenceChoiceGroup field="senderPictures" label="Sender pictures" choices={ON_OFF} />,
    )
    expect(screen.getByRole('button', { name: 'Off' })).toHaveAttribute('aria-pressed', 'true')

    fireEvent.click(screen.getByRole('button', { name: 'On' }))
    expect(value.setPreference).toHaveBeenCalledWith('senderPictures', true)
  })

  it('renders a choice through renderChoice', () => {
    renderGroup(
      {},
      <PreferenceChoiceGroup
        field="theme"
        label="Theme"
        choices={THEMES}
        renderChoice={(choice) => <span>{choice.label} sample</span>}
      />,
    )
    expect(screen.getByRole('button', { name: 'Dark sample' })).toBeInTheDocument()
  })
})
