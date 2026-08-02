/**
 * `NavUser` is Imapio's account switcher, modeled on GitHub's account menu: the
 * trigger shows the currently active mailbox; the menu opens on a card for that
 * account (which links to `/accounts/:id`'s per-account page, since it used to be
 * dead space) plus a nested "Switch account" submenu — GitHub's own pattern for this
 * exact case — listing every other configured account for one-click switching and
 * "Add another account," rather than flattening all of that into the main menu. A
 * link to `/settings` covers the rest (global two-factor authentication and — for
 * administrators — recovery). This replaces the former split where account switching
 * lived in its own rail icon/`Sheet` (`account-switcher.tsx`, now deleted) separate
 * from this menu.
 *
 * Imapio's `User` identity has no display name (data-model.md: `User.ID` is an
 * opaque UUID, "never derived from mailbox address") — there is no backend field to
 * show as a GitHub-style bold "name" over a muted email. `nameFromEmail` derives a
 * cosmetic, readable label from the mail account's `imapUsername` local-part purely
 * for display (e.g. "alice.smith@example.com" -> "Alice Smith"); the real identity
 * shown and truncated with an ellipsis underneath is the actual `imapUsername`.
 *
 * Fetches its own account list (`useAccounts`) rather than receiving one via props —
 * the rest of the sidebar only needs the *active* account's id, but this menu
 * specifically needs every configured account to list them as switch targets.
 */
import { useState } from 'react'
import { useNavigate } from 'react-router'
import { ArrowLeftRightIcon, ChevronRightIcon, SettingsIcon, UserPlusIcon } from 'lucide-react'
import { AddAccountDialog } from '@/components/add-account-dialog'
import { Avatar, AvatarFallback } from '@/components/ui/avatar'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuSub,
  DropdownMenuSubContent,
  DropdownMenuSubTrigger,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import {
  SidebarMenu,
  SidebarMenuButton,
  SidebarMenuItem,
  useSidebar,
} from '@/components/ui/sidebar'
import { useAccounts } from '@/hooks/use-accounts'
import { useSession } from '@/hooks/use-session'
import { logout } from '@/lib/api'
import { LogOutIcon } from 'lucide-react'

/** Cosmetic-only display label derived from an email's local-part — not a real name
 * field (Imapio's `User` has none). "alice.smith@x.com" -> "Alice Smith". */
function nameFromEmail(email: string): string {
  const localPart = email.split('@')[0] ?? email
  const words = localPart.split(/[._-]+/).filter(Boolean)
  if (words.length === 0) return email
  return words.map((word) => word[0]!.toUpperCase() + word.slice(1)).join(' ')
}

function initialsFor(displayName: string): string {
  const words = displayName.trim().split(/\s+/).filter(Boolean)
  if (words.length >= 2) return (words[0]![0]! + words[1]![0]!).toUpperCase()
  return displayName.slice(0, 2).toUpperCase()
}

export function NavUser() {
  const { isMobile } = useSidebar()
  const { session, activeAccountId, setActiveAccountId, setUnauthenticated } = useSession()
  const { data: accounts, refetch } = useAccounts()
  const navigate = useNavigate()

  const [signingOut, setSigningOut] = useState(false)
  const [addOpen, setAddOpen] = useState(false)

  const activeAccount = accounts?.find((account) => account.id === activeAccountId) ?? null
  const otherAccounts = accounts?.filter((account) => account.id !== activeAccountId) ?? []
  // Falls back to the session's userId only for the brief window before the accounts
  // list resolves — every real render past that has a matching AccountListItem.
  const activeEmail = activeAccount?.imapUsername ?? (session.status === 'authenticated' ? session.userId : '')
  const activeName = nameFromEmail(activeEmail)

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
                aria-label={activeName}
                tooltip={{ children: activeName, hidden: false }}
                className="size-9 justify-center p-0 data-open:bg-sidebar-accent data-open:text-sidebar-accent-foreground"
              />
            }
          >
            <Avatar>
              <AvatarFallback>{initialsFor(activeName)}</AvatarFallback>
            </Avatar>
          </DropdownMenuTrigger>
          <DropdownMenuContent
            className="w-72 rounded-lg p-2"
            side={isMobile ? 'bottom' : 'right'}
            align="end"
            sideOffset={4}
          >
            {/* Current account: a GitHub-style card that now does something —
                links to its own /accounts/:id page instead of sitting inert. */}
            <DropdownMenuItem
              onClick={() => activeAccountId && navigate(`/accounts/${activeAccountId}`)}
              disabled={!activeAccountId}
              className="items-center gap-2.5 rounded-lg border p-2.5"
            >
              <Avatar size="lg">
                <AvatarFallback>{initialsFor(activeName)}</AvatarFallback>
              </Avatar>
              <div className="grid min-w-0 flex-1 gap-0.5 text-left">
                <span className="truncate text-sm font-semibold">{activeName}</span>
                <span className="truncate text-xs text-muted-foreground">{activeEmail}</span>
              </div>
              <ChevronRightIcon className="size-4 shrink-0 text-muted-foreground" />
            </DropdownMenuItem>

            <DropdownMenuSeparator />

            <DropdownMenuSub>
              <DropdownMenuSubTrigger>
                <ArrowLeftRightIcon />
                Switch account
              </DropdownMenuSubTrigger>
              <DropdownMenuSubContent className="w-72 p-2">
                {otherAccounts.length > 0 && (
                  <div className="flex flex-col gap-1">
                    {otherAccounts.map((account) => {
                      const name = nameFromEmail(account.imapUsername)
                      return (
                        <DropdownMenuItem
                          key={account.id}
                          onClick={() => setActiveAccountId(account.id)}
                          className="items-center gap-2.5 rounded-lg border p-2.5"
                        >
                          <Avatar>
                            <AvatarFallback>{initialsFor(name)}</AvatarFallback>
                          </Avatar>
                          <div className="grid min-w-0 flex-1 gap-0.5 text-left">
                            <span className="truncate text-sm font-semibold">{name}</span>
                            <span className="truncate text-xs text-muted-foreground">{account.imapUsername}</span>
                          </div>
                          {account.credentialStatus === 'needs_update' && (
                            <span className="shrink-0 rounded bg-amber-500/10 px-1.5 py-0.5 text-xs whitespace-nowrap text-amber-700 dark:text-amber-400">
                              needs update
                            </span>
                          )}
                        </DropdownMenuItem>
                      )
                    })}
                    <DropdownMenuSeparator />
                  </div>
                )}
                <DropdownMenuItem onClick={() => setAddOpen(true)}>
                  <UserPlusIcon />
                  Add another account
                </DropdownMenuItem>
              </DropdownMenuSubContent>
            </DropdownMenuSub>

            <DropdownMenuSeparator />
            <DropdownMenuItem onClick={() => navigate('/settings')}>
              <SettingsIcon />
              Settings
            </DropdownMenuItem>
            <DropdownMenuSeparator />
            <DropdownMenuItem onClick={handleSignOut} disabled={signingOut}>
              <LogOutIcon />
              {signingOut ? 'Signing out…' : 'Sign out'}
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      </SidebarMenuItem>

      <AddAccountDialog
        open={addOpen}
        onOpenChange={setAddOpen}
        onAdded={(account) => {
          refetch()
          setActiveAccountId(account.id)
        }}
      />
    </SidebarMenu>
  )
}
