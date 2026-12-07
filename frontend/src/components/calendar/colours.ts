/**
 * The colours an event can take. The server stores the name (iCalendar's COLOR is a CSS colour
 * name, so other apps show it too); Eigenpost draws each in its own shade: a default blue and seven
 * hues apart from it and from each other, each dark enough to show as a 3 px bar on either theme.
 */
import type { EventColor } from '@eigenpost/api/types'
import type { TranslationKey } from '@/i18n'

export const DEFAULT_EVENT_COLOUR = '#3b82f6'

export const SWATCHES: { name: EventColor; colour: string; label: TranslationKey }[] = [
  { name: 'blue', colour: DEFAULT_EVENT_COLOUR, label: 'calendar.colour.blue' },
  { name: 'green', colour: '#16a34a', label: 'calendar.colour.green' },
  { name: 'red', colour: '#dc2626', label: 'calendar.colour.red' },
  { name: 'orange', colour: '#ea580c', label: 'calendar.colour.orange' },
  { name: 'yellow', colour: '#ca8a04', label: 'calendar.colour.yellow' },
  { name: 'purple', colour: '#9333ea', label: 'calendar.colour.purple' },
  { name: 'pink', colour: '#db2777', label: 'calendar.colour.pink' },
  { name: 'teal', colour: '#0d9488', label: 'calendar.colour.teal' },
]

/** The shade an event is drawn in; one without a colour is blue. */
export function eventColour(color: EventColor | null): string {
  return SWATCHES.find((swatch) => swatch.name === color)?.colour ?? DEFAULT_EVENT_COLOUR
}

/** An event block's fill: its colour at 15% over the page. */
export function tint(colour: string): string {
  return `color-mix(in oklch, ${colour} 15%, var(--background))`
}
