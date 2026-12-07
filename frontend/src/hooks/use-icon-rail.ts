import { useSidebar } from '@eigenpost/ui/components/sidebar'

/** True while the sidebar is the collapsed icon rail (768 px and wider). Rail entries
 * render icons and tooltips only then; otherwise (expanded, or the phone's sheet)
 * labels and counts. */
export function useIconRail(): boolean {
  const { state, isMobile } = useSidebar()
  return state === 'collapsed' && !isMobile
}

/** Sizing for every rail button: collapsed, a 36px square with the icon centred
 * (overriding the primitive's 32px icon mode, to match the original rail); expanded, a
 * 36px-high row with the icon in the same place. 44px on a coarse pointer (a comfortable
 * tap), with the rail widened to match (`RAIL_WIDTH`). */
export const RAIL_BUTTON =
  'h-9 px-2.5 group-data-[collapsible=icon]:size-9! group-data-[collapsible=icon]:justify-center group-data-[collapsible=icon]:p-0! pointer-coarse:h-11 pointer-coarse:group-data-[collapsible=icon]:size-11!'

/** The collapsed rail's width, for `SidebarProvider`: the button plus the group's
 * 8px padding each side and the 1px border. */
export const RAIL_WIDTH = '[--sidebar-width-icon:calc(3rem+1px)]! pointer-coarse:[--sidebar-width-icon:calc(3.75rem+1px)]!'
