/**
 * `NavUser` (adapted from shadcn's sidebar-09 block): shows the currently active mail
 * account and a real sign-out action, replacing the block's sample "Upgrade to Pro /
 * Account / Billing / Notifications" menu — none of which exist in this app.
 */
import { useState } from 'react'
import {
  Avatar,
  AvatarFallback,
} from '@/components/ui/avatar'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import {
  SidebarMenu,
  SidebarMenuButton,
  SidebarMenuItem,
  useSidebar,
} from '@/components/ui/sidebar'
import { useSession } from '@/hooks/use-session'
import { logout } from '@/lib/api'
import { ChevronsUpDownIcon, LogOutIcon } from 'lucide-react'

export interface NavUserProps {
  imapUsername: string
  isAdministrator: boolean
}

function initialsFor(name: string): string {
  return name.slice(0, 2).toUpperCase()
}

export function NavUser({ imapUsername, isAdministrator }: NavUserProps) {
  const { isMobile } = useSidebar()
  const { setUnauthenticated } = useSession()
  const [signingOut, setSigningOut] = useState(false)

  async function handleSignOut() {
    setSigningOut(true)
    try {
      await logout()
    } catch {
      // Fail-safe: clear local session state regardless (matches the app's
      // prior SignOutButton behavior — logout is documented idempotent, and
      // even an offline/failed request shouldn't leave stale mail reachable).
    } finally {
      setUnauthenticated()
      setSigningOut(false)
    }
  }

  return (
    <SidebarMenu>
      <SidebarMenuItem>
        <DropdownMenu>
          <DropdownMenuTrigger
            render={
              <SidebarMenuButton
                size="lg"
                className="md:h-8 md:p-0 data-open:bg-sidebar-accent data-open:text-sidebar-accent-foreground"
              />
            }
          >
            <Avatar className="h-8 w-8 rounded-lg">
              <AvatarFallback className="rounded-lg">{initialsFor(imapUsername)}</AvatarFallback>
            </Avatar>
            <div className="grid flex-1 text-left text-sm leading-tight">
              <span className="truncate font-medium">{imapUsername}</span>
              {isAdministrator && <span className="truncate text-xs">Administrator</span>}
            </div>
            <ChevronsUpDownIcon className="ml-auto size-4" />
          </DropdownMenuTrigger>
          <DropdownMenuContent
            className="min-w-56 rounded-lg"
            side={isMobile ? 'bottom' : 'right'}
            align="end"
            sideOffset={4}
          >
            <DropdownMenuLabel className="p-0 font-normal">
              <div className="flex items-center gap-2 px-1 py-1.5 text-left text-sm">
                <Avatar className="h-8 w-8 rounded-lg">
                  <AvatarFallback className="rounded-lg">{initialsFor(imapUsername)}</AvatarFallback>
                </Avatar>
                <div className="grid flex-1 text-left text-sm leading-tight">
                  <span className="truncate font-medium">{imapUsername}</span>
                </div>
              </div>
            </DropdownMenuLabel>
            <DropdownMenuSeparator />
            <DropdownMenuItem onClick={handleSignOut} disabled={signingOut}>
              <LogOutIcon />
              {signingOut ? 'Signing out…' : 'Sign out'}
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      </SidebarMenuItem>
    </SidebarMenu>
  )
}
