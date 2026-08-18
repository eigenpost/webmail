/**
 * `AppSidebar` is Imapio's one real sidebar: a slim, permanent icon-only rail (no
 * expand/collapse mechanic — every button is always icon-sized, every button carries
 * its own hover tooltip for its name). The earlier "sidebar-09 mail block" adoption
 * nested three `<Sidebar>`s (an outer `collapsible="icon"` wrapper whose collapse
 * state nothing ever read or toggled, plus two inner `collapsible="none"` panels — a
 * generic icon rail and a separate wide folder-name-list panel — that were visually
 * near-identical and both effectively fixed-width): three components doing the work
 * of one, with the outer one not actually doing anything, and folder names taking up
 * their own whole panel. Here, folders (`folder-list.tsx`) are rail icons themselves;
 * `message-list.tsx` shows the selected folder's actual name as its header now that
 * the rail itself never shows text.
 */
import * as React from 'react'
import { MailIcon, PenSquareIcon } from 'lucide-react'
import { FiltersButton } from '@/components/filters-button'
import { FolderList, type FolderListProps } from '@/components/folder-list'
import type { SpecialFolders } from '@/lib/api-types'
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
} from '@/components/ui/sidebar'

export interface AppSidebarProps extends React.ComponentProps<typeof Sidebar> {
  accountId: string
  folders: FolderListProps['folders']
  foldersLoading: FolderListProps['loading']
  foldersError: FolderListProps['error']
  /** From `App.tsx`'s shared `useFolders` call — forwarded to `FolderList` so it can
   * derive protected-folder status (research.md §3, `specs/006-search-and-folder-
   * management-frontend`). */
  specialFolders?: SpecialFolders | null
  /** `App.tsx`'s `refetchFolders`, forwarded to `FolderList` as its `refetch` prop so
   * a successful create/rename/delete/subscribe/unsubscribe updates the rail. Reuses
   * the same `onFoldersChanged` name `MessageList`/`MessageView` already use for this
   * exact callback. */
  onFoldersChanged?: () => void
  selectedFolder: string | null
  onSelectFolder: (folderName: string) => void
  onCompose: () => void
}

export function AppSidebar({
  accountId,
  folders,
  foldersLoading,
  foldersError,
  specialFolders,
  onFoldersChanged,
  selectedFolder,
  onSelectFolder,
  onCompose,
  ...props
}: AppSidebarProps) {
  return (
    <Sidebar
      collapsible="none"
      className="w-[calc(var(--sidebar-width-icon)+1px)]! border-r"
      {...props}
    >
      <SidebarHeader>
        <SidebarMenu>
          <SidebarMenuItem>
            <SidebarMenuButton size="lg" aria-label="Imapio" className="size-9 cursor-default justify-center p-0">
              <MailIcon className="size-4" />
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
                  tooltip={{ children: 'Compose', hidden: false }}
                  className="size-9 justify-center bg-primary p-0 text-primary-foreground hover:bg-primary/90"
                >
                  <PenSquareIcon />
                </SidebarMenuButton>
              </SidebarMenuItem>
            </SidebarMenu>
          </SidebarGroupContent>
        </SidebarGroup>

        <SidebarGroup>
          <SidebarGroupContent>
            <FolderList
              accountId={accountId}
              folders={folders}
              loading={foldersLoading}
              error={foldersError}
              specialFolders={specialFolders}
              refetch={onFoldersChanged}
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
        <NavUser />
      </SidebarFooter>
    </Sidebar>
  )
}
