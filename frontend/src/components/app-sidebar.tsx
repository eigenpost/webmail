/**
 * `AppSidebar` is Eigenpost's one sidebar, shadcn's `collapsible="icon"`. From 768 px,
 * collapsed (the default) it is a slim icon rail whose buttons carry hover tooltips for
 * their names; expanded (the trigger at the bottom of the rail, or Ctrl/Cmd+B) it shows
 * each folder's name and unread count and the labels of the other entries, with no
 * tooltips. Either way it pushes the main area over rather than covering it, and the
 * primitive remembers the state in its cookie (`lib/sidebar-state.ts` reads it back).
 * Below 768 px it is the primitive's sheet with labels, opened by the menu button in the
 * list and message headers and closed again by choosing a folder or compose
 * (Settings and the account menu leave or remount the mailbox). Filters live in Settings.
 */
import * as React from 'react'
import { PanelLeftCloseIcon, PanelLeftOpenIcon, PenSquareIcon } from 'lucide-react'
import { BrandLogo } from '@eigenpost/session/brand-logo'
import { FolderList, type FolderListProps } from '@/components/folder-list'
import { NavUser } from '@/components/nav-user'
import { Unavailable } from '@eigenpost/ui/components/unavailable'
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
} from '@eigenpost/ui/components/sidebar'
import { useOfflineReason } from '@/context/connection-context'
import { RAIL_BUTTON, useIconRail } from '@/hooks/use-icon-rail'
import { useT } from '@/i18n'
import { cn } from '@eigenpost/ui/lib/utils'

export interface AppSidebarProps extends React.ComponentProps<typeof Sidebar> {
  folders: FolderListProps['folders']
  foldersLoading: FolderListProps['loading']
  foldersError: FolderListProps['error']
  selectedFolder: string | null
  /** Each folder's URL: folders render as links to it. */
  folderHref?: FolderListProps['folderHref']
  /** Right-click on a folder. */
  folderMenu?: FolderListProps['menu']
  /** Messages dragged from the list onto a folder. */
  messageDrop?: FolderListProps['messageDrop']
  onSelectFolder: (folderName: string) => void
  /** Compose; Shift+click asks for it in a window of its own. */
  onCompose: (inNewWindow: boolean) => void
}

export function AppSidebar({
  folders,
  foldersLoading,
  foldersError,
  folderMenu,
  messageDrop,
  selectedFolder,
  folderHref,
  onSelectFolder,
  onCompose,
  ...props
}: AppSidebarProps) {
  const t = useT()
  const { setOpenMobile } = useSidebar()
  const iconOnly = useIconRail()
  // Compose saves to the server as it goes, so it waits for the connection.
  const offlineReason = useOfflineReason()

  return (
    <Sidebar collapsible="icon" {...props}>
      {/* As tall as the pane bars, so the logo sits level with the folder's name; taller only for a
          logo the brand sets taller. */}
      <SidebarHeader className="min-h-(--pane-bar) shrink-0 justify-center py-0">
        {/* Not a button: the logo does nothing, so it takes no tab stop. The page's banner, so
            it sits in a landmark like everything else on the page. */}
        <header className={cn(RAIL_BUTTON, 'flex h-auto min-h-9 items-center px-1.5 pointer-coarse:h-auto pointer-coarse:min-h-11')}>
          <BrandLogo compact={iconOnly} />
        </header>
      </SidebarHeader>

      <SidebarContent>
        <SidebarGroup>
          <SidebarGroupContent>
            <SidebarMenu>
              <SidebarMenuItem>
                {offlineReason !== undefined ? (
                  // The reason takes the name's tooltip place; the label stays its name.
                  <Unavailable reason={offlineReason}>
                    <SidebarMenuButton
                      aria-label={t('shell.sidebar.compose')}
                      className={cn(RAIL_BUTTON, 'bg-primary text-primary-foreground hover:bg-primary hover:text-primary-foreground')}
                    >
                      <PenSquareIcon />
                      {!iconOnly && <span>{t('shell.sidebar.compose')}</span>}
                    </SidebarMenuButton>
                  </Unavailable>
                ) : (
                  <SidebarMenuButton
                    onClick={(event) => {
                      setOpenMobile(false)
                      onCompose(event.shiftKey)
                    }}
                    aria-label={t('shell.sidebar.compose')}
                    tooltip={{ children: t('shell.sidebar.compose'), hidden: !iconOnly }}
                    className={cn(
                      RAIL_BUTTON,
                      'bg-primary text-primary-foreground hover:bg-primary/90 hover:text-primary-foreground',
                    )}
                  >
                    <PenSquareIcon />
                    {!iconOnly && <span>{t('shell.sidebar.compose')}</span>}
                  </SidebarMenuButton>
                )}
              </SidebarMenuItem>
            </SidebarMenu>
          </SidebarGroupContent>
        </SidebarGroup>

        {/* Fills the sidebar so a right-click below the last folder still reaches the folder
            list's own menu (New folder). */}
        <SidebarGroup className="flex-1">
          <SidebarGroupContent className="flex flex-1 flex-col">
            {/* The folders are the page's navigation, a landmark of their own. */}
            <nav aria-label={t('shell.folderList.label')} className="flex flex-1 flex-col">
              <FolderList
                folders={folders}
                loading={foldersLoading}
                error={foldersError}
                selectedFolder={selectedFolder}
                folderHref={folderHref}
                menu={folderMenu}
                messageDrop={messageDrop}
                onSelectFolder={(folderName) => {
                  setOpenMobile(false)
                  onSelectFolder(folderName)
                }}
              />
            </nav>
          </SidebarGroupContent>
        </SidebarGroup>

      </SidebarContent>

      <SidebarFooter>
        <SidebarToggle />
        <NavUser />
      </SidebarFooter>
    </Sidebar>
  )
}

/** The rail's own expand/collapse button. */
function SidebarToggle() {
  const t = useT()
  const { open, isMobile, toggleSidebar } = useSidebar()
  const iconOnly = useIconRail()
  if (isMobile) {
    return null
  }
  const label = open ? t('shell.sidebar.collapseSidebar') : t('shell.sidebar.expandSidebar')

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
          {open ? <PanelLeftCloseIcon className="rtl:-scale-x-100" /> : <PanelLeftOpenIcon className="rtl:-scale-x-100" />}
          {!iconOnly && <span>{t('shell.sidebar.collapse')}</span>}
        </SidebarMenuButton>
      </SidebarMenuItem>
    </SidebarMenu>
  )
}
