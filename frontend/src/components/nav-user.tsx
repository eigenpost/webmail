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
 * show as a GitHub-style bold "name" over a muted email. `accountName` derives a
 * cosmetic, readable label from the mail account's address (`accountAddress`) local-part purely
 * for display (e.g. "alice.smith@example.com" -> "Alice Smith"); the real identity
 * shown and truncated with an ellipsis underneath is that address.
 *
 * Fetches its own account list (`useAccounts`) rather than receiving one via props —
 * the rest of the sidebar only needs the *active* account's id, but this menu
 * specifically needs every configured account to list them as switch targets.
 *
 * On touch the same entries expand in place above the user row instead: a dropdown with a
 * submenu is fiddly with a finger and covers the sidebar it came from, while a region in the
 * footer keeps every account one tap away at full width.
 */
import { useContext, useState } from 'react'
import { useLocation, useNavigate } from 'react-router'
import {
  ArrowLeftRightIcon,
  CalendarCogIcon,
  CalendarIcon,
  CheckIcon,
  ChevronRightIcon,
  ChevronsUpDownIcon,
  DownloadIcon,
  KeyboardIcon,
  LogOutIcon,
  SettingsIcon,
  UserPlusIcon,
} from 'lucide-react'
import { AddAccountDialog } from '@/components/add-account-dialog'
import { Avatar, AvatarFallback } from '@imapio/ui/components/avatar'
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from '@imapio/ui/components/collapsible'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuSub,
  DropdownMenuSubContent,
  DropdownMenuSubTrigger,
  DropdownMenuTrigger,
} from '@imapio/ui/components/dropdown-menu'
import { Separator } from '@imapio/ui/components/separator'
import {
  SidebarMenu,
  SidebarMenuButton,
  SidebarMenuItem,
  useSidebar,
} from '@imapio/ui/components/sidebar'
import { useAccountSwitch, useTabAccount } from '@/context/account-switch-context'
import { useShowShortcuts } from '@/context/shortcuts-context'
import { CalendarContext, useSheet } from '@/context/calendar-context'
import { useLayoutMode } from '@/hooks/use-layout-mode'
import { Unavailable, UnavailableMenuItem } from '@imapio/ui/components/unavailable'
import { RAIL_BUTTON, useIconRail } from '@/hooks/use-icon-rail'
import { useTouch } from '@imapio/ui/hooks/use-touch'
import { useAccounts } from '@/hooks/use-accounts'
import { useSession } from '@/hooks/use-session'
import { useT } from '@/i18n'
import { accountName, formatInitials } from '@/lib/format-address'
import { useInstallPrompt } from '@/lib/install-prompt'
import { accountAddress } from '@/lib/account-address'
import { cn } from '@imapio/ui/lib/utils'
import { logout } from '@/lib/api'
import { signOutDevice } from '@/lib/push'
import type { AccountListItem } from '@imapio/api/types'

const CALENDAR_SETTINGS_PATH = '/settings/calendar'

export function NavUser() {
  const t = useT()
  const { isMobile, setOpen, setOpenMobile } = useSidebar()
  const iconOnly = useIconRail()
  const touch = useTouch()
  const { session, activeAccountId, setUnauthenticated } = useSession()
  const { requestAccountSwitch } = useAccountSwitch()
  const { data: accounts, refetch } = useAccounts()
  // Outside the mailbox (Settings opened directly) nothing else gives the tab its account.
  useTabAccount(accounts)
  const navigate = useNavigate()
  const showShortcuts = useShowShortcuts()
  const { canInstall, install } = useInstallPrompt()
  // Phones have no room for the header's Calendar button: the right sheet opens from here.
  const sheet = useSheet()
  const calendar = useContext(CalendarContext)
  const { pathname } = useLocation()
  const sheetHere = useLayoutMode() === 'phone' && sheet !== null && calendar !== null && pathname.startsWith('/mail/')
  const sheetReason = calendar?.unavailable ? t('calendar.sheet.unavailable') : undefined

  const [signingOut, setSigningOut] = useState(false)
  const [addOpen, setAddOpen] = useState(false)
  const [expanded, setExpanded] = useState(false)

  const activeAccount = accounts?.find((account) => account.id === activeAccountId) ?? null
  const otherAccounts = accounts?.filter((account) => account.id !== activeAccountId) ?? []
  // Falls back to the session's userId only for the brief window before the accounts
  // list resolves — every real render past that has a matching AccountListItem.
  const activeEmail = activeAccount
    ? accountAddress(activeAccount)
    : session.status === 'authenticated'
      ? session.userId
      : ''
  const activeName = accountName(activeEmail)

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

  const addAccountDialog = (
    <AddAccountDialog
      open={addOpen}
      onOpenChange={setAddOpen}
      onAdded={(account) => {
        refetch()
        requestAccountSwitch(account.id)
      }}
    />
  )

  if (touch) {
    // The collapsed rail is too narrow for names, so opening the region widens the sidebar
    // first; the region stays shut while the rail is collapsed.
    const open = expanded && !iconOnly
    // Every entry leaves the region behind: it collapses, and on a phone the sidebar sheet
    // closes so the chosen screen shows.
    const leave = (action: () => void) => () => {
      setExpanded(false)
      setOpenMobile(false)
      action()
    }
    return (
      <SidebarMenu>
        <SidebarMenuItem>
          <Collapsible
            open={open}
            onOpenChange={(next) => {
              if (next && iconOnly) setOpen(true)
              setExpanded(next)
            }}
            className="flex flex-col"
          >
            <CollapsibleContent className="h-(--collapsible-panel-height) overflow-hidden transition-[height] duration-(--motion-base) ease-motion data-ending-style:h-0 data-starting-style:h-0">
              <div className="flex max-h-[50dvh] flex-col gap-1 overflow-y-auto overscroll-contain pb-2">
                {/* The other accounts only: the row below already names the one this is. */}
                {otherAccounts.length > 0 && (
                  <ul className="flex flex-col gap-1">
                    {otherAccounts.map((account) => (
                      <TouchAccountRow
                        key={account.id}
                        account={account}
                        current={false}
                        needsUpdateLabel={t('shell.navUser.needsUpdate')}
                        onSelect={leave(() => requestAccountSwitch(account.id))}
                      />
                    ))}
                  </ul>
                )}
                <SidebarMenuButton className="h-11" onClick={leave(() => setAddOpen(true))}>
                  <UserPlusIcon />
                  <span>{t('shell.navUser.addAccount')}</span>
                </SidebarMenuButton>
                {sheetHere &&
                  (sheetReason !== undefined ? (
                    <Unavailable reason={sheetReason}>
                      <SidebarMenuButton className="h-11">
                        <CalendarIcon />
                        <span>{t('calendar.sheet.calendar')}</span>
                      </SidebarMenuButton>
                    </Unavailable>
                  ) : (
                    <SidebarMenuButton className="h-11" onClick={leave(() => sheet?.setOpen(true))}>
                      <CalendarIcon />
                      <span>{t('calendar.sheet.calendar')}</span>
                    </SidebarMenuButton>
                  ))}
                {calendar !== null && (
                  <SidebarMenuButton className="h-11" onClick={leave(() => navigate(CALENDAR_SETTINGS_PATH))}>
                    <CalendarCogIcon />
                    <span>{t('shell.navUser.calendarSettings')}</span>
                  </SidebarMenuButton>
                )}
                <SidebarMenuButton className="h-11" onClick={leave(() => navigate('/settings'))}>
                  <SettingsIcon />
                  <span>{t('shell.navUser.settings')}</span>
                </SidebarMenuButton>
                {canInstall && (
                  <SidebarMenuButton className="h-11" onClick={leave(install)}>
                    <DownloadIcon />
                    <span>{t('shell.navUser.installApp')}</span>
                  </SidebarMenuButton>
                )}
                <Separator className="my-1" />
                <SidebarMenuButton className="h-11" onClick={handleSignOut} disabled={signingOut}>
                  <LogOutIcon className="rtl:-scale-x-100" />
                  <span>{signingOut ? t('shell.navUser.signingOut') : t('shell.navUser.signOut')}</span>
                </SidebarMenuButton>
              </div>
            </CollapsibleContent>
            <CollapsibleTrigger
              render={
                <SidebarMenuButton
                  aria-label={activeName}
                  className={cn(
                    RAIL_BUTTON,
                    'px-0.5 data-panel-open:bg-sidebar-accent data-panel-open:text-sidebar-accent-foreground pointer-coarse:h-14',
                  )}
                />
              }
            >
              <Avatar>
                <AvatarFallback>{formatInitials(activeName)}</AvatarFallback>
              </Avatar>
              {/* Name and address, like the desktop menu's card: the row says whose mail this is. */}
              {!iconOnly && (
                <span className="grid min-w-0 flex-1 text-start leading-tight">
                  <span className="truncate font-medium">{activeName}</span>
                  <span className="truncate text-xs text-muted-foreground">{activeEmail}</span>
                </span>
              )}
              {/* Up and down: it opens in place above the row and closes back into it. */}
              {!iconOnly && <ChevronsUpDownIcon className="me-1.5 shrink-0 text-muted-foreground" />}
            </CollapsibleTrigger>
          </Collapsible>
        </SidebarMenuItem>
        {addAccountDialog}
      </SidebarMenu>
    )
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
                      const name = accountName(email)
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
            {sheetHere &&
              (sheetReason !== undefined ? (
                <UnavailableMenuItem reason={sheetReason} icon={<CalendarIcon />}>
                  {t('calendar.sheet.calendar')}
                </UnavailableMenuItem>
              ) : (
                <DropdownMenuItem
                  onClick={() => {
                    setOpenMobile(false)
                    sheet?.setOpen(true)
                  }}
                >
                  <CalendarIcon />
                  {t('calendar.sheet.calendar')}
                </DropdownMenuItem>
              ))}
            {calendar !== null && (
              <DropdownMenuItem onClick={() => navigate(CALENDAR_SETTINGS_PATH)}>
                <CalendarCogIcon />
                {t('shell.navUser.calendarSettings')}
              </DropdownMenuItem>
            )}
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

      {addAccountDialog}
    </SidebarMenu>
  )
}

/** One account in the touch region: a full-width 56 px row. The current account is marked
 * and opens its settings; any other switches to it. */
function TouchAccountRow({
  account,
  current,
  needsUpdateLabel,
  onSelect,
}: {
  account: AccountListItem
  current: boolean
  needsUpdateLabel: string
  onSelect: () => void
}) {
  const email = accountAddress(account)
  const name = accountName(email)
  return (
    <li>
      <SidebarMenuButton
        aria-current={current ? 'true' : undefined}
        onClick={onSelect}
        className="h-14 gap-2.5 px-2"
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
            {needsUpdateLabel}
          </span>
        )}
        {current && <CheckIcon className="text-foreground" />}
      </SidebarMenuButton>
    </li>
  )
}
