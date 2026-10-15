/**
 * `AppSidebar` is Imapio's one sidebar, shadcn's `collapsible="icon"`. Collapsed (the
 * default) it is a slim icon rail whose buttons carry hover tooltips for their names;
 * expanded (the trigger at the bottom of the rail, or Ctrl/Cmd+B) it shows each folder's
 * name and unread count and the labels of the other entries, with no tooltips. Either
 * way it pushes the main area over rather than covering it, and the primitive remembers
 * the state in its cookie (`lib/sidebar-state.ts` reads it back). On mobile it is a sheet
 * opened by a floating trigger.
 */
import * as React from 'react'
import { MailIcon, PanelLeftCloseIcon, PanelLeftOpenIcon, PenSquareIcon } from 'lucide-react'
import { FiltersButton } from '@/components/filters-button'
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
  SidebarTrigger,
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
  onSelectFolder: (folderName: string) => void
  onCompose: () => void
}

export function AppSidebar({
  accountId,
  folders,
  foldersLoading,
  foldersError,
  selectedFolder,
  onSelectFolder,
  onCompose,
  ...props
}: AppSidebarProps) {
  const { isMobile } = useSidebar()
  const iconOnly = useIconRail()

  return (
    <>
      {isMobile && (
        <SidebarTrigger
          aria-label="Open sidebar"
          className="fixed bottom-3 left-3 z-20 border bg-background shadow-sm"
        />
      )}
      <Sidebar collapsible="icon" {...props}>
        <SidebarHeader>
          <SidebarMenu>
            <SidebarMenuItem>
              <SidebarMenuButton aria-label="Imapio" className={cn(RAIL_BUTTON, 'cursor-default font-semibold')}>
                <MailIcon className="size-4" />
                {!iconOnly && <span>Imapio</span>}
              </SidebarMenuButton>
            </SidebarMenuItem>
          </SidebarMenu>
        </SidebarHeader>

        <SidebarContent>
          <SidebarGroup>
            <SidebarGroupContent>
              <SidebarMenu>
                <SidebarMenuItem>
                  <SidebarMenuButton
                    onClick={onCompose}
                    aria-label="Compose"
                    tooltip="Compose"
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
                onSelectFolder={onSelectFolder}
              />
            </SidebarGroupContent>
          </SidebarGroup>

          <SidebarGroup>
            <SidebarGroupContent>
              <SidebarMenu>
                <SidebarMenuItem>
                  <FiltersButton accountId={accountId} />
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
    </>
  )
}

/** The rail's own expand/collapse button. */
function SidebarToggle() {
  const { open, isMobile, toggleSidebar } = useSidebar()
  const iconOnly = useIconRail()
  const expanded = open || isMobile
  const text = isMobile ? 'Close' : 'Collapse'
  const label = expanded ? `${text} sidebar` : 'Expand sidebar'

  return (
    <SidebarMenu>
      <SidebarMenuItem>
        <SidebarMenuButton
          onClick={toggleSidebar}
          aria-label={label}
          aria-expanded={expanded}
          tooltip={label}
          className={cn(RAIL_BUTTON, 'text-sidebar-foreground/70')}
        >
          {expanded ? <PanelLeftCloseIcon /> : <PanelLeftOpenIcon />}
          {!iconOnly && <span>{text}</span>}
        </SidebarMenuButton>
      </SidebarMenuItem>
    </SidebarMenu>
  )
}
