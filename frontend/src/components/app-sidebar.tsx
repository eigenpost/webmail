/**
 * `AppSidebar` (adapted from shadcn's sidebar-09 block): the icon rail is this app's
 * real top-level sections (Mail, Filters, Security, and — only for administrators —
 * Admin recovery), not the block's sample Inbox/Drafts/Sent/Junk/Trash. The second
 * panel hosts the real, already-tested `FolderList` in place of the block's sample
 * mail teasers, with the account/compose/filters/security actions in its header
 * (replacing the block's sample "Unreads" toggle and search input).
 */
import * as React from 'react'
import { AccountSwitcher } from '@/components/account-switcher'
import { ComposeButton } from '@/components/compose-button'
import { FiltersButton } from '@/components/filters-button'
import { FolderList } from '@/components/folder-list'
import { NavUser } from '@/components/nav-user'
import { TwoFactorSettings } from '@/components/two-factor-settings'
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
import { useSession } from '@/hooks/use-session'
import { InboxIcon, MailIcon, ShieldUserIcon } from 'lucide-react'

export interface AppSidebarProps extends React.ComponentProps<typeof Sidebar> {
  accountId: string
  imapUsername: string
  selectedFolder: string | null
  onSelectFolder: (folderName: string) => void
}

type Section = 'mail' | 'filters' | 'security' | 'admin'

export function AppSidebar({
  accountId,
  imapUsername,
  selectedFolder,
  onSelectFolder,
  ...props
}: AppSidebarProps) {
  const { session } = useSession()
  const isAdministrator = session.status === 'authenticated' && session.isAdministrator
  const [activeSection, setActiveSection] = React.useState<Section>('mail')

  const navItems: Array<{ id: Section; title: string; icon: React.ReactNode }> = [
    { id: 'mail', title: 'Mail', icon: <InboxIcon /> },
  ]

  return (
    <Sidebar collapsible="icon" className="overflow-hidden *:data-[sidebar=sidebar]:flex-row" {...props}>
      {/* Icon rail: this app's real top-level sections, not sample nav items. */}
      <Sidebar collapsible="none" className="w-[calc(var(--sidebar-width-icon)+1px)]! border-r">
        <SidebarHeader>
          <SidebarMenu>
            <SidebarMenuItem>
              <SidebarMenuButton size="lg" className="md:h-8 md:p-0 cursor-default">
                <div className="flex aspect-square size-8 items-center justify-center rounded-lg bg-sidebar-primary text-sidebar-primary-foreground">
                  <MailIcon className="size-4" />
                </div>
                <div className="grid flex-1 text-left text-sm leading-tight">
                  <span className="truncate font-medium">Imapio</span>
                </div>
              </SidebarMenuButton>
            </SidebarMenuItem>
          </SidebarMenu>
        </SidebarHeader>
        <SidebarContent>
          <SidebarGroup>
            <SidebarGroupContent className="px-1.5 md:px-0">
              <SidebarMenu>
                {navItems.map((item) => (
                  <SidebarMenuItem key={item.id}>
                    <SidebarMenuButton
                      tooltip={{ children: item.title, hidden: false }}
                      onClick={() => setActiveSection(item.id)}
                      isActive={activeSection === item.id}
                      className="px-2.5 md:px-2"
                    >
                      {item.icon}
                      <span>{item.title}</span>
                    </SidebarMenuButton>
                  </SidebarMenuItem>
                ))}
                <SidebarMenuItem>
                  <FiltersButton accountId={accountId} />
                </SidebarMenuItem>
                <SidebarMenuItem>
                  <TwoFactorSettings />
                </SidebarMenuItem>
                {isAdministrator && (
                  <SidebarMenuItem>
                    <SidebarMenuButton
                      tooltip={{ children: 'Admin recovery', hidden: false }}
                      render={<a href="/admin" />}
                      className="px-2.5 md:px-2"
                    >
                      <ShieldUserIcon />
                      <span>Admin recovery</span>
                    </SidebarMenuButton>
                  </SidebarMenuItem>
                )}
              </SidebarMenu>
            </SidebarGroupContent>
          </SidebarGroup>
        </SidebarContent>
        <SidebarFooter>
          <NavUser imapUsername={imapUsername} isAdministrator={isAdministrator} />
        </SidebarFooter>
      </Sidebar>

      {/* Second panel: real folders, with the real account/compose actions in its header. */}
      <Sidebar collapsible="none" className="hidden flex-1 md:flex">
        <SidebarHeader className="gap-3.5 border-b p-4">
          <div className="flex w-full items-center justify-between">
            <div className="text-base font-medium text-foreground">Folders</div>
            <div className="flex items-center gap-2">
              <AccountSwitcher />
              <ComposeButton accountId={accountId} />
            </div>
          </div>
        </SidebarHeader>
        <SidebarContent>
          <SidebarGroup className="px-0">
            <SidebarGroupContent>
              <FolderList accountId={accountId} selectedFolder={selectedFolder} onSelectFolder={onSelectFolder} />
            </SidebarGroupContent>
          </SidebarGroup>
        </SidebarContent>
      </Sidebar>
    </Sidebar>
  )
}
