/**
 * `NavUser` is Imapio's account switcher, modeled on GitHub's account menu: the
 * trigger shows the currently active mailbox; the menu opens on a card for that
 * account (which opens that account's row in Settings → Accounts,
 * `/settings/accounts/:id`) plus a nested "Switch account" submenu — GitHub's own pattern for this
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
 * cosmetic, readable label from the mail account's address (`accountAddress`) local-part purely
 * for display (e.g. "alice.smith@example.com" -> "Alice Smith"); the real identity
 * shown and truncated with an ellipsis underneath is that address.
 *
 * Fetches its own account list (`useAccounts`) rather than receiving one via props —
 * the rest of the sidebar only needs the *active* account's id, but this menu
 * specifically needs every configured account to list them as switch targets.
 */
import { useState } from 'react'
import { useNavigate } from 'react-router'
import { ArrowLeftRightIcon, ChevronRightIcon, DownloadIcon, KeyboardIcon, SettingsIcon, UserPlusIcon } from 'lucide-react'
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
import { useAccountSwitch, useTabAccount } from '@/context/account-switch-context'
import { useShowShortcuts } from '@/context/shortcuts-context'
import { RAIL_BUTTON, useIconRail } from '@/hooks/use-icon-rail'
import { useAccounts } from '@/hooks/use-accounts'
import { useSession } from '@/hooks/use-session'
import { useT } from '@/i18n'
import { formatInitials } from '@/lib/format-address'
import { useInstallPrompt } from '@/lib/install-prompt'
import { accountAddress } from '@/lib/account-address'
import { cn } from '@/lib/utils'
import { logout } from '@/lib/api'
import { signOutDevice } from '@/lib/push'
import { LogOutIcon } from 'lucide-react'

/** Cosmetic-only display label derived from an email's local-part — not a real name
 * field (Imapio's `User` has none). "alice.smith@example.com" -> "Alice Smith". */
function nameFromEmail(email: string): string {
  const localPart = email.split('@')[0] ?? email
  const words = localPart.split(/[._-]+/).filter(Boolean)
  if (words.length === 0) return email
  return words.map((word) => word[0]!.toUpperCase() + word.slice(1)).join(' ')
}

export function NavUser() {
  const t = useT()
  const { isMobile } = useSidebar()
  const iconOnly = useIconRail()
  const { session, activeAccountId, setUnauthenticated } = useSession()
  const { requestAccountSwitch } = useAccountSwitch()
  const { data: accounts, refetch } = useAccounts()
  // Outside the mailbox (Settings opened directly) nothing else gives the tab its account.
  useTabAccount(accounts)
  const navigate = useNavigate()
  const showShortcuts = useShowShortcuts()
  const { canInstall, install } = useInstallPrompt()

  const [signingOut, setSigningOut] = useState(false)
  const [addOpen, setAddOpen] = useState(false)

  const activeAccount = accounts?.find((account) => account.id === activeAccountId) ?? null
  const otherAccounts = accounts?.filter((account) => account.id !== activeAccountId) ?? []
  // Falls back to the session's userId only for the brief window before the accounts
  // list resolves — every real render past that has a matching AccountListItem.
  const activeEmail = activeAccount
    ? accountAddress(activeAccount)
    : session.status === 'authenticated'
      ? session.userId
      : ''
  const activeName = nameFromEmail(activeEmail)

  async function handleSignOut() {
    setSigningOut(true)
    // First, while the session still lets the server drop this device; it never throws.
    await signOutDevice()
    try {
      await logout()
    } catch (err) {
      // Sign out locally regardless: a failed request must not leave mail reachable.
      // The screen unmounts on sign-out, so the failure is logged, not shown.
      console.warn('Sign-out request failed; signed out locally', err)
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
                tooltip={{ children: activeName, hidden: !iconOnly }}
                className={cn(
                  RAIL_BUTTON,
                  'px-0.5 data-open:bg-sidebar-accent data-open:text-sidebar-accent-foreground',
                )}
              />
            }
          >
            <Avatar>
              <AvatarFallback>{formatInitials(activeName)}</AvatarFallback>
            </Avatar>
            {!iconOnly && <span>{activeName}</span>}
          </DropdownMenuTrigger>
          <DropdownMenuContent
            className="w-72 rounded-lg p-2"
            side={isMobile ? 'bottom' : 'inline-end'}
            align="end"
            sideOffset={4}
          >
            {/* Current account: a GitHub-style card that opens its row in
                Settings → Accounts. */}
            <DropdownMenuItem
              onClick={() => activeAccountId && navigate(`/settings/accounts/${encodeURIComponent(activeAccountId)}`)}
              disabled={!activeAccountId}
              className="items-center gap-2.5 rounded-lg border p-2.5"
            >
              <Avatar size="lg">
                <AvatarFallback>{formatInitials(activeName)}</AvatarFallback>
              </Avatar>
              <div className="grid min-w-0 flex-1 gap-0.5 text-start">
                <span className="truncate text-sm font-semibold">{activeName}</span>
                <span className="truncate text-xs text-muted-foreground">{activeEmail}</span>
              </div>
              <ChevronRightIcon className="size-4 shrink-0 text-muted-foreground rtl:-scale-x-100" />
            </DropdownMenuItem>

            <DropdownMenuSeparator />

            <DropdownMenuSub>
              <DropdownMenuSubTrigger>
                <ArrowLeftRightIcon />
                {t('shell.navUser.switchAccount')}
              </DropdownMenuSubTrigger>
              <DropdownMenuSubContent className="w-72 p-2">
                {otherAccounts.length > 0 && (
                  <div className="flex flex-col gap-1">
                    {otherAccounts.map((account) => {
                      const email = accountAddress(account)
                      const name = nameFromEmail(email)
                      return (
                        <DropdownMenuItem
                          key={account.id}
                          onClick={() => requestAccountSwitch(account.id)}
                          className="items-center gap-2.5 rounded-lg border p-2.5"
                        >
                          <Avatar>
                            <AvatarFallback>{formatInitials(name)}</AvatarFallback>
                          </Avatar>
                          <div className="grid min-w-0 flex-1 gap-0.5 text-start">
                            <span className="truncate text-sm font-semibold">{name}</span>
                            <span className="truncate text-xs text-muted-foreground">{email}</span>
                          </div>
                          {account.credentialStatus === 'needs_update' && (
                            <span className="shrink-0 rounded bg-amber-500/10 px-1.5 py-0.5 text-xs whitespace-nowrap text-amber-700 dark:text-amber-400">
                              {t('shell.navUser.needsUpdate')}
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
                  {t('shell.navUser.addAccount')}
                </DropdownMenuItem>
              </DropdownMenuSubContent>
            </DropdownMenuSub>

            <DropdownMenuSeparator />
            <DropdownMenuItem onClick={() => navigate('/settings')}>
              <SettingsIcon />
              {t('shell.navUser.settings')}
            </DropdownMenuItem>
            {showShortcuts && (
              <DropdownMenuItem onClick={showShortcuts}>
                <KeyboardIcon />
                {t('shell.navUser.shortcuts')}
              </DropdownMenuItem>
            )}
            {canInstall && (
              <DropdownMenuItem onClick={install}>
                <DownloadIcon />
                {t('shell.navUser.installApp')}
              </DropdownMenuItem>
            )}
            <DropdownMenuSeparator />
            <DropdownMenuItem onClick={handleSignOut} disabled={signingOut}>
              <LogOutIcon className="rtl:-scale-x-100" />
              {signingOut ? t('shell.navUser.signingOut') : t('shell.navUser.signOut')}
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      </SidebarMenuItem>

      <AddAccountDialog
        open={addOpen}
        onOpenChange={setAddOpen}
        onAdded={(account) => {
          refetch()
          requestAccountSwitch(account.id)
        }}
      />
    </SidebarMenu>
  )
}
