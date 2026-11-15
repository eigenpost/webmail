/** `PreferenceChoiceGroup`: one preference as pressed toggle buttons. */
import { fireEvent, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { ChoiceGroup, PreferenceChoiceGroup } from '@/components/preference-choice-group'
import { PreferencesContext, type PreferencesValue } from '@/context/preferences-context'
import { ON_OFF } from '@/lib/preference-choices'
import type { Preferences } from '@/lib/preferences'

function renderGroup(preferences: Preferences, ui: React.ReactNode) {
  const value: PreferencesValue = { preferences, setPreference: vi.fn(), resetLayout: vi.fn(), setFolderOrder: vi.fn(), setNotifyFolders: vi.fn(), setNotifyChoice: vi.fn() }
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

describe('ChoiceGroup (R14)', () => {
  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('shows the value given and reports a change', () => {
    const onChange = vi.fn()
    render(<ChoiceGroup label="Theme" choices={THEMES} value="dark" onChange={onChange} />)

    expect(screen.getByRole('button', { name: 'Dark' })).toHaveAttribute('aria-pressed', 'true')
    fireEvent.click(screen.getByRole('button', { name: 'Light' }))
    expect(onChange).toHaveBeenCalledWith('light')
  })

  it('disables every choice when disabled', () => {
    render(<ChoiceGroup label="Theme" choices={THEMES} value="dark" onChange={vi.fn()} disabled />)

    for (const button of screen.getAllByRole('button')) expect(button).toBeDisabled()
  })

  // The stacking is a container query: the group's wrapper is the container, and the
  // group stacks below a width estimated from its labels (0.5 rem a character, 1.5 rem
  // a button, plus `choiceExtraEm`), rounded up to a fixed threshold.
  it('stacks below the threshold its labels need', () => {
    render(<ChoiceGroup label="Theme" choices={THEMES} value="dark" onChange={vi.fn()} />)

    const group = screen.getByRole('group', { name: 'Theme' })
    expect(group.parentElement).toHaveClass('@container')
    // Light, Dark, System: 4 + 3.5 + 4.5 + 3 × 0.125 + 0.25 = 12.6 rem → 16.
    expect(group).toHaveClass('@max-[16rem]:flex-col', '@max-[16rem]:w-full')
    expect(group.className).not.toMatch(/@max-\[(18|20|22|24|26|28|32|36|40)rem\]/)
  })

  it('adds choiceExtraEm per choice to the estimate', () => {
    render(<ChoiceGroup label="Theme" choices={THEMES} value="dark" onChange={vi.fn()} choiceExtraEm={3.5} />)

    // 12.6 + 3 × 3.5 = 23.1 rem → 24.
    expect(screen.getByRole('group', { name: 'Theme' })).toHaveClass('@max-[24rem]:flex-col', '@max-[24rem]:w-full')
  })

  it('uses the widest threshold for labels wider than every one', () => {
    const wide = [
      { value: 'a', label: 'A very long first choice label here' },
      { value: 'b', label: 'A very long second choice label here' },
      { value: 'c', label: 'A very long third choice label here' },
    ]
    render(<ChoiceGroup label="Wide" choices={wide} value="a" onChange={vi.fn()} />)

    expect(screen.getByRole('group', { name: 'Wide' })).toHaveClass('@max-[40rem]:flex-col')
  })

  it('scrolls the pressed choice back into view after a change', () => {
    vi.spyOn(window, 'requestAnimationFrame').mockImplementation((callback) => {
      callback(0)
      return 0
    })
    const scrollIntoView = vi.spyOn(Element.prototype, 'scrollIntoView')
    render(<ChoiceGroup label="Theme" choices={THEMES} value="dark" onChange={vi.fn()} />)

    const light = screen.getByRole('button', { name: 'Light' })
    fireEvent.click(light)

    expect(scrollIntoView).toHaveBeenCalledTimes(1)
    expect(scrollIntoView.mock.contexts[0]).toBe(light)
    expect(scrollIntoView).toHaveBeenCalledWith({ block: 'nearest' })
  })
})
