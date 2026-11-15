/** Settings → Appearance (specs/020 R7, R11; contracts/ui.md "Settings copy"). */
import { fireEvent, render, screen, within } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { AppearanceSettingsSection } from '@/components/appearance-settings-section'
import { PreferencesContext, type PreferencesValue } from '@/context/preferences-context'
import type { Preferences } from '@/lib/preferences'
import { brand } from '@/lib/brand'

function renderSection(preferences: Preferences = {}) {
  const value: PreferencesValue = { preferences, setPreference: vi.fn(), resetLayout: vi.fn(), setFolderOrder: vi.fn(), setNotifyFolders: vi.fn(), setNotifyChoice: vi.fn() }
  render(
    <PreferencesContext value={value}>
      <AppearanceSettingsSection />
    </PreferencesContext>,
  )
  return value
}

describe('AppearanceSettingsSection', () => {
  it.each([
    ['Theme', 'Light, dark, or follow your device.'],
    ['Density', 'How much space the message list uses.'],
    ['Clock', 'How times are shown everywhere.'],
    ['Text size', `Size of text across ${brand.name}. Emails keep their own sizes.`],
    ['Sender pictures', "Show the sender's initials beside each message."],
    ['Preview line', 'Show the first words of each message in the list.'],
    ['Reading pane', 'Open messages next to the list, or on their own.'],
    ['Contrast', 'Darker secondary text and borders.'],
    ['Reduce motion', 'Turn off animations, even if your device allows them.'],
  ])('describes %s', (label, description) => {
    renderSection()
    expect(screen.getByRole('group', { name: label })).toHaveAccessibleDescription(description)
  })

  it('describes Reset layout', () => {
    renderSection()
    expect(screen.getByRole('button', { name: 'Reset layout' })).toHaveAccessibleDescription(
      'Return the folder and message list widths to their defaults.',
    )
  })

  it('shows each choice in order with the defaults pressed', () => {
    renderSection()
    const choices = (label: string) =>
      within(screen.getByRole('group', { name: label }))
        .getAllByRole('button')
        .map((button) => [button.textContent, button.getAttribute('aria-pressed')])

    expect(choices('Theme')).toEqual([
      ['Light', 'false'],
      ['Dark', 'false'],
      ['System', 'true'],
    ])
    expect(choices('Density')).toEqual([
      ['Comfortable', 'true'],
      ['Compact', 'false'],
    ])
    expect(choices('Sender pictures')).toEqual([
      ['On', 'true'],
      ['Off', 'false'],
    ])
    expect(choices('Reading pane')).toEqual([
      ['Right', 'true'],
      ['Off', 'false'],
    ])
    expect(choices('Contrast')).toEqual([
      ['Standard', 'true'],
      ['High', 'false'],
    ])
    expect(choices('Reduce motion')).toEqual([
      ['System', 'true'],
      ['Always', 'false'],
    ])
  })

  it('shows 14:05 on each clock choice', () => {
    renderSection()
    const clock = within(screen.getByRole('group', { name: 'Clock' }))

    expect(clock.getByRole('button', { name: /^Automatic · (14:05|2:05\sPM)$/u })).toHaveAttribute(
      'aria-pressed',
      'true',
    )
    expect(clock.getByRole('button', { name: /^12-hour · 2:05\sPM$/u })).toBeInTheDocument()
    expect(clock.getByRole('button', { name: '24-hour · 14:05' })).toBeInTheDocument()
  })

  it('shows "Aa" on each text size choice', () => {
    renderSection({ textSize: 'large' })
    const buttons = within(screen.getByRole('group', { name: 'Text size' })).getAllByRole('button')

    expect(buttons.map((button) => button.textContent)).toEqual(['AaSmall', 'AaDefault', 'AaLarge'])
    expect(buttons[2]).toHaveAccessibleName('Large')
    expect(buttons[2]).toHaveAttribute('aria-pressed', 'true')
  })

  it('sets a choice', () => {
    const value = renderSection()
    fireEvent.click(screen.getByRole('button', { name: 'Compact' }))
    fireEvent.click(within(screen.getByRole('group', { name: 'Clock' })).getByRole('button', { name: /^24-hour/ }))

    expect(value.setPreference).toHaveBeenCalledWith('density', 'compact')
    expect(value.setPreference).toHaveBeenCalledWith('clock', '24h')
  })

  it('disables Reset layout while both widths are the defaults', () => {
    renderSection({ theme: 'dark' })
    expect(screen.getByRole('button', { name: 'Reset layout' })).toBeDisabled()
  })

  it.each<Preferences>([{ sidebarWidth: 300 }, { listWidth: 500 }])('resets a saved width (%o)', (preferences) => {
    const value = renderSection(preferences)
    const reset = screen.getByRole('button', { name: 'Reset layout' })
    expect(reset).toBeEnabled()

    fireEvent.click(reset)
    expect(value.resetLayout).toHaveBeenCalledTimes(1)
  })

  describe('grouping (R14)', () => {
    afterEach(() => {
      vi.restoreAllMocks()
    })

    function optionsUnder(heading: string) {
      const section = screen.getByRole('heading', { level: 3, name: heading }).closest('section')!
      return [
        ...within(section)
          .getAllByRole('group')
          .map((group) => group.getAttribute('aria-labelledby'))
          .map((id) => document.getElementById(id!)!.textContent),
        ...within(section)
          .queryAllByRole('button', { name: 'Reset layout' })
          .map((button) => button.textContent),
      ]
    }

    it('has the two sub-headings in order under Appearance', () => {
      renderSection()

      expect(screen.getAllByRole('heading').map((heading) => [heading.tagName, heading.textContent])).toEqual([
        ['H2', 'Appearance'],
        ['H3', 'Theme and text'],
        ['H3', 'Message list'],
      ])
    })

    it('puts each option under its sub-heading, in order', () => {
      renderSection()

      expect(optionsUnder('Theme and text')).toEqual(['Theme', 'Clock', 'Text size', 'Contrast', 'Reduce motion'])
      expect(optionsUnder('Message list')).toEqual([
        'Density',
        'Sender pictures',
        'Preview line',
        'Reading pane',
        'Reset layout',
      ])
    })

    it('scrolls the pressed text size back into view', () => {
      vi.spyOn(window, 'requestAnimationFrame').mockImplementation((callback) => {
        callback(0)
        return 0
      })
      const scrollIntoView = vi.spyOn(Element.prototype, 'scrollIntoView')
      const value = renderSection()

      const large = within(screen.getByRole('group', { name: 'Text size' })).getByRole('button', { name: 'Large' })
      fireEvent.click(large)

      expect(value.setPreference).toHaveBeenCalledWith('textSize', 'large')
      expect(scrollIntoView.mock.contexts).toEqual([large])
    })
  })
})
