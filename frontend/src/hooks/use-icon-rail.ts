import { useSidebar } from '@/components/ui/sidebar'

/** True while the sidebar is the collapsed icon rail (768 px and wider). Rail entries
 * render icons and tooltips only then; otherwise (expanded, or the phone's sheet)
 * labels and counts. */
export function useIconRail(): boolean {
  const { state, isMobile } = useSidebar()
  return state === 'collapsed' && !isMobile
}

/** Sizing for every rail button: collapsed, a 36px square with the icon centred
 * (overriding the primitive's 32px icon mode, to match the original rail); expanded, a
 * 36px-high row with the icon in the same place. */
export const RAIL_BUTTON =
  'h-9 px-2.5 group-data-[collapsible=icon]:size-9! group-data-[collapsible=icon]:justify-center group-data-[collapsible=icon]:p-0!'
