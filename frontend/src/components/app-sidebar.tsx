/**
 * `AppSidebar` is Imapio's one sidebar, shadcn's `collapsible="icon"`. From 768 px,
 * collapsed (the default) it is a slim icon rail whose buttons carry hover tooltips for
 * their names; expanded (the trigger at the bottom of the rail, or Ctrl/Cmd+B) it shows
 * each folder's name and unread count and the labels of the other entries, with no
 * tooltips. Either way it pushes the main area over rather than covering it, and the
 * primitive remembers the state in its cookie (`lib/sidebar-state.ts` reads it back).
 * Below 768 px it is the primitive's sheet with labels, opened by the menu button in the
 * list and message headers and closed again by choosing a folder, compose or filters
 * (spec 015; Settings and the account menu leave or remount the mailbox).
 */
import * as React from 'react'
import { PanelLeftCloseIcon, PanelLeftOpenIcon, PenSquareIcon } from 'lucide-react'
import { BrandLogo } from '@/components/brand-logo'
import { FiltersButton } from '@/components/filters-button'
import { FiltersPanel } from '@/components/filters-panel'
import { FolderList, type FolderListProps } from '@/components/folder-list'
import { NavUser } from '@/components/nav-user'
import {
  Sidebar,
  SidebarContent,
  SidebarFooter,
  SidebarGroup,
  SidebarGroupContent,
  SidebarHeader,
  SidebarMenu,
  SidebarMenuButton,
  SidebarMenuItem,
  useSidebar,
} from '@/components/ui/sidebar'
import { RAIL_BUTTON, useIconRail } from '@/hooks/use-icon-rail'
import { cn } from '@/lib/utils'

export interface AppSidebarProps extends React.ComponentProps<typeof Sidebar> {
  accountId: string
  folders: FolderListProps['folders']
  foldersLoading: FolderListProps['loading']
  foldersError: FolderListProps['error']
  selectedFolder: string | null
  /** Each folder's URL: folders render as links to it (spec 020 R9). */
  folderHref?: FolderListProps['folderHref']
  onSelectFolder: (folderName: string) => void
  onCompose: () => void
}

export function AppSidebar({
  accountId,
  folders,
  foldersLoading,
  foldersError,
  selectedFolder,
  folderHref,
  onSelectFolder,
  onCompose,
  ...props
}: AppSidebarProps) {
  const { setOpenMobile } = useSidebar()
  const iconOnly = useIconRail()
  // Owned here, outside the sheet, so closing the sheet doesn't unmount the panel.
  const [filtersOpen, setFiltersOpen] = React.useState(false)

  return (
    <>
    <Sidebar collapsible="icon" {...props}>
      <SidebarHeader>
        {/* Not a button: the logo does nothing, so it takes no tab stop. */}
        <div className={cn(RAIL_BUTTON, 'flex items-center px-1.5')}>
          <BrandLogo compact={iconOnly} />
        </div>
      </SidebarHeader>

      <SidebarContent>
        <SidebarGroup>
          <SidebarGroupContent>
            <SidebarMenu>
              <SidebarMenuItem>
                <SidebarMenuButton
                  onClick={() => {
                    setOpenMobile(false)
                    onCompose()
                  }}
                  aria-label="Compose"
                  tooltip={{ children: 'Compose', hidden: !iconOnly }}
                  className={cn(
                    RAIL_BUTTON,
                    'bg-primary text-primary-foreground hover:bg-primary/90 hover:text-primary-foreground',
                  )}
                >
                  <PenSquareIcon />
                  {!iconOnly && <span>Compose</span>}
                </SidebarMenuButton>
              </SidebarMenuItem>
            </SidebarMenu>
          </SidebarGroupContent>
        </SidebarGroup>

        <SidebarGroup>
          <SidebarGroupContent>
            <FolderList
              folders={folders}
              loading={foldersLoading}
              error={foldersError}
              selectedFolder={selectedFolder}
              folderHref={folderHref}
              onSelectFolder={(folderName) => {
                setOpenMobile(false)
                onSelectFolder(folderName)
              }}
            />
          </SidebarGroupContent>
        </SidebarGroup>

        <SidebarGroup>
          <SidebarGroupContent>
            <SidebarMenu>
              <SidebarMenuItem>
                <FiltersButton
                  accountId={accountId}
                  onOpen={() => {
                    setOpenMobile(false)
                    setFiltersOpen(true)
                  }}
                />
              </SidebarMenuItem>
            </SidebarMenu>
          </SidebarGroupContent>
        </SidebarGroup>
      </SidebarContent>

      <SidebarFooter>
        <SidebarToggle />
        <NavUser />
      </SidebarFooter>
    </Sidebar>
    <FiltersPanel accountId={accountId} open={filtersOpen} onOpenChange={setFiltersOpen} />
    </>
  )
}

/** The rail's own expand/collapse button. */
function SidebarToggle() {
  const { open, isMobile, toggleSidebar } = useSidebar()
  const iconOnly = useIconRail()
  if (isMobile) {
    return null
  }
  const label = open ? 'Collapse sidebar' : 'Expand sidebar'

  return (
    <SidebarMenu>
      <SidebarMenuItem>
        <SidebarMenuButton
          onClick={toggleSidebar}
          aria-label={label}
          aria-expanded={open}
          tooltip={label}
          className={cn(RAIL_BUTTON, 'text-sidebar-foreground/70')}
        >
          {open ? <PanelLeftCloseIcon /> : <PanelLeftOpenIcon />}
          {!iconOnly && <span>Collapse</span>}
        </SidebarMenuButton>
      </SidebarMenuItem>
    </SidebarMenu>
  )
}
