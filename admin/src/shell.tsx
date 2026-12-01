/**
 * The admin app's frame, in the webmail's look: a sidebar with the sections in groups, collapsing to
 * icons on a desktop and a sheet on a phone, ending in the signed-in person's menu; beside it a top bar
 * with the page's name, the domain being looked at and the command menu, then the open page.
 */
import { useEffect, useState, useSyncExternalStore } from 'react'
import { Link, NavLink, Outlet, useLocation } from 'react-router'
import {
  ChevronRightIcon,
  ChevronsUpDownIcon,
  ExternalLinkIcon,
  LanguagesIcon,
  LogOutIcon,
  MonitorIcon,
  MoonIcon,
  ServerIcon,
  SunIcon,
} from 'lucide-react'
import { listAccounts, logout } from '@imapio/api'
import { AuthShell } from '@imapio/session/auth-shell'
import { brand, useBrand } from '@imapio/session/brand'
import { BrandLogo } from '@imapio/session/brand-logo'
import { useSession } from '@imapio/session/use-session'
import { Avatar, AvatarFallback } from '@imapio/ui/components/avatar'
import { Button } from '@imapio/ui/components/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSeparator,
  DropdownMenuSub,
  DropdownMenuSubContent,
  DropdownMenuSubTrigger,
  DropdownMenuTrigger,
} from '@imapio/ui/components/dropdown-menu'
import {
  Sidebar,
  SidebarContent,
  SidebarFooter,
  SidebarGroup,
  SidebarGroupContent,
  SidebarGroupLabel,
  SidebarHeader,
  SidebarInset,
  SidebarMenu,
  SidebarMenuButton,
  SidebarMenuItem,
  SidebarProvider,
  SidebarRail,
  SidebarTrigger,
  useSidebar,
} from '@imapio/ui/components/sidebar'
import { getLanguage, languages, setLanguage, subscribeLanguage, useT } from '@/i18n'
import { keepLanguage, setTheme, useTheme, type ThemeChoice } from '@/device-prefs'
import { SECTION_GROUPS, sectionAt } from '@/section-list'
import { DomainScope, DomainsProvider, ScopeSync } from '@/scope'
import { useScopedPath } from '@/scope-state'
import { CommandMenu } from '@/command-menu'
import { AppInfoProvider } from '@/app-info'
import { useAppInfo, useBundled } from '@/app-info-state'
import { Unavailable } from '@imapio/ui/components/unavailable'

/** Ends the session here, even when the request fails: the screen must not stay signed in. */
function useSignOut(): { signOut: () => void; signingOut: boolean } {
  const { setUnauthenticated } = useSession()
  const [signingOut, setSigningOut] = useState(false)
  return {
    signingOut,
    signOut: () => {
      setSigningOut(true)
      logout()
        .catch((err: unknown) => console.warn('Sign-out request failed; signed out here', err))
        .finally(() => {
          setUnauthenticated()
          setSigningOut(false)
        })
    },
  }
}

/** The signed-in person's address: their primary account's. Null until known. */
function usePrimaryAddress(): string | null {
  const [address, setAddress] = useState<string | null>(null)
  useEffect(() => {
    let cancelled = false
    listAccounts()
      .then((accounts) => {
        const primary = accounts.find((account) => account.isPrimary) ?? accounts[0]
        if (!cancelled && primary) setAddress(primary.address ?? primary.imapUsername)
      })
      .catch((err: unknown) => console.warn('Could not load the signed-in address', err))
    return () => {
      cancelled = true
    }
  }, [])
  return address
}

/** A phone's menu closes once a section is picked. */
function CloseMenuOnNavigate() {
  const { pathname } = useLocation()
  const { setOpenMobile } = useSidebar()
  useEffect(() => setOpenMobile(false), [pathname, setOpenMobile])
  return null
}

/** A cosmetic name from the address's local part, as the webmail's menu shows it: "alice.smith" → "Alice Smith". */
function nameFromAddress(address: string): string {
  const words = (address.split('@')[0] ?? address).split(/[._-]+/).filter(Boolean)
  if (words.length === 0) return address
  return words.map((word) => word[0]!.toUpperCase() + word.slice(1)).join(' ')
}

function NavUser() {
  const t = useT()
  const { isMobile, state } = useSidebar()
  const { signOut, signingOut } = useSignOut()
  const address = usePrimaryAddress()
  const app = useAppInfo()
  const theme = useTheme()
  const language = useSyncExternalStore(subscribeLanguage, getLanguage)
  const name = address === null ? '' : nameFromAddress(address)
  const initial = name ? name[0]!.toUpperCase() : ''
  const iconOnly = state === 'collapsed' && !isMobile

  const themes: Array<{ value: ThemeChoice; label: string; Icon: typeof SunIcon }> = [
    { value: 'system', label: t('admin.theme.system'), Icon: MonitorIcon },
    { value: 'light', label: t('admin.theme.light'), Icon: SunIcon },
    { value: 'dark', label: t('admin.theme.dark'), Icon: MoonIcon },
  ]

  function chooseLanguage(code: string) {
    keepLanguage(code)
    setLanguage(code).catch((err: unknown) => console.error(`Couldn't load ${code}`, err))
  }

  return (
    <SidebarMenu>
      <SidebarMenuItem>
        <DropdownMenu>
          <DropdownMenuTrigger
            render={
              <SidebarMenuButton
                size="lg"
                aria-label={address ?? t('admin.account')}
                tooltip={{ children: address ?? t('admin.account'), hidden: !iconOnly }}
                className="data-popup-open:bg-sidebar-accent data-popup-open:text-sidebar-accent-foreground"
              />
            }
          >
            <Avatar className="size-8">
              <AvatarFallback>{initial}</AvatarFallback>
            </Avatar>
            <span className="grid min-w-0 flex-1 text-start leading-tight">
              <span className="truncate font-medium">{name}</span>
              <span className="truncate text-xs text-muted-foreground">{address}</span>
            </span>
            <ChevronsUpDownIcon className="ms-auto text-muted-foreground" />
          </DropdownMenuTrigger>
          <DropdownMenuContent className="w-64" side={isMobile ? 'top' : 'inline-end'} align="end" sideOffset={4}>
            <DropdownMenuGroup>
              <DropdownMenuLabel className="flex items-center gap-2 px-1.5 py-1.5 font-normal">
                <Avatar className="size-8">
                  <AvatarFallback>{initial}</AvatarFallback>
                </Avatar>
                <span className="grid min-w-0 flex-1 leading-tight">
                  <span className="truncate text-sm font-medium text-foreground">{name}</span>
                  <span className="truncate text-xs">{address}</span>
                </span>
              </DropdownMenuLabel>
            </DropdownMenuGroup>
            <DropdownMenuSeparator />
            {app?.webmailUrl ? (
              <DropdownMenuItem render={<a href={app.webmailUrl} target="_blank" rel="noopener" />}>
                <ExternalLinkIcon className="rtl:-scale-x-100" />
                {t('admin.openWebmail')}
              </DropdownMenuItem>
            ) : (
              // Shown even when it can't be used, with the reason as a muted line, so it isn't a mystery
              // why there is no way to the webmail from here.
              <DropdownMenuItem disabled aria-description={t('admin.webmailNotSet')} className="items-start data-disabled:opacity-100">
                <span className="mt-0.5 flex opacity-50">
                  <ExternalLinkIcon className="rtl:-scale-x-100" />
                </span>
                <span className="flex min-w-0 flex-col">
                  <span className="opacity-50">{t('admin.openWebmail')}</span>
                  {app !== undefined && <span className="text-xs text-muted-foreground">{t('admin.webmailNotSet')}</span>}
                </span>
              </DropdownMenuItem>
            )}
            <DropdownMenuSub>
              <DropdownMenuSubTrigger>
                {theme === 'dark' ? <MoonIcon /> : theme === 'light' ? <SunIcon /> : <MonitorIcon />}
                {t('admin.theme')}
              </DropdownMenuSubTrigger>
              <DropdownMenuSubContent>
                <DropdownMenuRadioGroup value={theme} onValueChange={(value: ThemeChoice) => setTheme(value)}>
                  {themes.map(({ value, label, Icon }) => (
                    <DropdownMenuRadioItem key={value} value={value} closeOnClick>
                      <Icon />
                      {label}
                    </DropdownMenuRadioItem>
                  ))}
                </DropdownMenuRadioGroup>
              </DropdownMenuSubContent>
            </DropdownMenuSub>
            <DropdownMenuSub>
              <DropdownMenuSubTrigger>
                <LanguagesIcon />
                {t('admin.language')}
              </DropdownMenuSubTrigger>
              <DropdownMenuSubContent className="max-h-80">
                <DropdownMenuRadioGroup value={language} onValueChange={(value: string) => chooseLanguage(value)}>
                  {languages.map((item) => (
                    <DropdownMenuRadioItem key={item.code} value={item.code} lang={item.code} closeOnClick>
                      {item.name}
                    </DropdownMenuRadioItem>
                  ))}
                </DropdownMenuRadioGroup>
              </DropdownMenuSubContent>
            </DropdownMenuSub>
            <DropdownMenuSeparator />
            <DropdownMenuItem onClick={signOut} disabled={signingOut}>
              <LogOutIcon className="rtl:-scale-x-100" />
              {t('admin.signOut')}
            </DropdownMenuItem>
            {app?.version && (
              <>
                <DropdownMenuSeparator />
                <DropdownMenuGroup>
                  <DropdownMenuLabel className="flex items-center gap-2 px-1.5 py-1 text-xs font-normal">
                    <ServerIcon aria-hidden="true" className="size-3.5" />
                    <span className="truncate">{t('admin.serverVersion', { version: app.version })}</span>
                  </DropdownMenuLabel>
                </DropdownMenuGroup>
              </>
            )}
          </DropdownMenuContent>
        </DropdownMenu>
      </SidebarMenuItem>
    </SidebarMenu>
  )
}

function isActive(pathname: string, path: string): boolean {
  return path === '' ? pathname === '/' : pathname === `/${path}` || pathname.startsWith(`/${path}/`)
}

function Navigation() {
  const t = useT()
  const { pathname } = useLocation()
  const scoped = useScopedPath()
  const bundled = useBundled()
  const { isMobile, state } = useSidebar()
  const iconOnly = state === 'collapsed' && !isMobile
  return (
    // One landmark for the whole sidebar, the brand and the account menu included.
    <nav aria-label={t('admin.title')} className="flex min-h-0 flex-1 flex-col">
      <SidebarHeader className="h-pane-bar flex-row items-center border-b px-3 group-data-[collapsible=icon]:px-2">
        <Link to={scoped('/')} aria-label={t('admin.section.overview')} className="flex min-w-0 rounded-md text-sm outline-none focus-visible:ring-2 focus-visible:ring-ring">
          <BrandLogo className="text-sm group-data-[collapsible=icon]:hidden" />
          <BrandLogo compact className="hidden group-data-[collapsible=icon]:flex" />
        </Link>
      </SidebarHeader>
      <SidebarContent>
        {SECTION_GROUPS.map((group, index) => (
          <SidebarGroup key={group.label ?? index}>
            {group.label !== null && <SidebarGroupLabel>{t(group.label)}</SidebarGroupLabel>}
            <SidebarGroupContent>
              <SidebarMenu>
                {group.sections.map((section) => {
                  const label = t(section.label)
                  if (section.bundledOnly && bundled === false) {
                    // Shown, not hidden, so it's plain what this install can't do.
                    return (
                      <SidebarMenuItem key={section.path}>
                        <Unavailable reason={iconOnly ? t('admin.bundledOnly.item', { section: label }) : t('admin.bundledOnly')}>
                          <SidebarMenuButton aria-label={label} isActive={isActive(pathname, section.path)}>
                            <section.icon />
                            <span>{label}</span>
                          </SidebarMenuButton>
                        </Unavailable>
                      </SidebarMenuItem>
                    )
                  }
                  return (
                    <SidebarMenuItem key={section.path}>
                      <SidebarMenuButton
                        isActive={isActive(pathname, section.path)}
                        tooltip={label}
                        render={<NavLink to={scoped(`/${section.path}`)} end={section.path === ''} />}
                      >
                        <section.icon />
                        <span>{label}</span>
                      </SidebarMenuButton>
                    </SidebarMenuItem>
                  )
                })}
              </SidebarMenu>
            </SidebarGroupContent>
          </SidebarGroup>
        ))}
      </SidebarContent>
      <SidebarFooter className="border-t">
        <NavUser />
      </SidebarFooter>
    </nav>
  )
}

/** The tab's title follows the page: "Mailboxes · Imapio admin". */
function useDocumentTitle(section: string) {
  const t = useT()
  useBrand()
  const name = brand.name
  useEffect(() => {
    document.title = t('admin.documentTitle', { section, brand: name })
  }, [t, section, name])
}

function TopBar() {
  const t = useT()
  const { pathname } = useLocation()
  const at = sectionAt(pathname)
  const title = at ? t(at.section.label) : t('admin.title')
  useDocumentTitle(title)
  const kind = at?.section.scope ?? 'none'
  return (
    <header className="flex h-pane-bar shrink-0 items-center gap-2 border-b px-3">
      <ScopeSync kind={kind} />
      <SidebarTrigger />
      <p className="flex min-w-0 items-center gap-1 text-sm max-sm:hidden">
        {at?.group.label && (
          <>
            <span className="truncate text-muted-foreground">{t(at.group.label)}</span>
            <ChevronRightIcon aria-hidden="true" className="size-3.5 shrink-0 text-muted-foreground rtl:-scale-x-100" />
          </>
        )}
        <span className="truncate font-medium">{title}</span>
      </p>
      <span aria-hidden="true" className="h-4 w-px shrink-0 bg-border max-sm:hidden" />
      <DomainScope kind={kind} />
      <span className="ms-auto flex shrink-0 items-center">
        <CommandMenu />
      </span>
    </header>
  )
}

export function AdminShell() {
  return (
    <AppInfoProvider>
      <ShellFrame />
    </AppInfoProvider>
  )
}

function ShellFrame() {
  const t = useT()
  return (
    <DomainsProvider>
      <SidebarProvider className="h-app">
        <a
          href="#content"
          className="fixed start-2 top-2 z-[60] -translate-y-16 rounded-md bg-background px-3 py-2 text-sm font-medium shadow-md ring-1 ring-foreground/10 focus-visible:translate-y-0 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
        >
          {t('admin.skipToContent')}
        </a>
        <CloseMenuOnNavigate />
        <Sidebar collapsible="icon">
          <Navigation />
          <SidebarRail />
        </Sidebar>
        <SidebarInset className="min-h-0 min-w-0 overflow-hidden">
          <TopBar />
          {/* A size container: the pages' tables turn into stacked rows by the room they have, which the
              sidebar's width changes as much as the screen's. */}
          <div id="content" tabIndex={-1} className="@container min-h-0 min-w-0 flex-1 overflow-y-auto p-4 outline-none sm:p-6">
            <Outlet />
          </div>
        </SidebarInset>
      </SidebarProvider>
    </DomainsProvider>
  )
}

/** Signed in here, but not an administrator: only Sign out. */
export function NotAdministrator() {
  const t = useT()
  const { signOut, signingOut } = useSignOut()
  return (
    <AuthShell title={t('admin.title')}>
      <p className="mb-4 text-sm text-muted-foreground">{t('auth.errors.administratorRequired')}</p>
      <Button type="button" variant="outline" className="w-full" disabled={signingOut} onClick={signOut}>
        {t('admin.signOut')}
      </Button>
    </AuthShell>
  )
}
