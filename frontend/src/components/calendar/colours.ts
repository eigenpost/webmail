/**
 * The colours a calendar can take: the server's default blue and seven hues apart from it and from
 * each other, each dark enough to carry a white tick and to show as a 3 px bar on either theme.
 */
import type { TranslationKey } from '@/i18n'

export const DEFAULT_CALENDAR_COLOUR = '#3b82f6'

export const SWATCHES: { colour: string; name: TranslationKey }[] = [
  { colour: DEFAULT_CALENDAR_COLOUR, name: 'calendar.colour.blue' },
  { colour: '#16a34a', name: 'calendar.colour.green' },
  { colour: '#dc2626', name: 'calendar.colour.red' },
  { colour: '#ea580c', name: 'calendar.colour.orange' },
  { colour: '#ca8a04', name: 'calendar.colour.yellow' },
  { colour: '#9333ea', name: 'calendar.colour.purple' },
  { colour: '#db2777', name: 'calendar.colour.pink' },
  { colour: '#0d9488', name: 'calendar.colour.teal' },
]

/** An event block's fill: its calendar's colour at 15% over the page. */
export function tint(colour: string): string {
  return `color-mix(in oklch, ${colour} 15%, var(--background))`
}
