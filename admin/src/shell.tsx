/**
 * The admin app's frame, in the webmail's look: a sidebar with the sections and the signed-in person
 * with Sign out, the open section beside it. On a phone the sidebar is a menu, opened from the bar.
 */
import { useEffect, useState } from 'react'
import { NavLink, Outlet, useLocation } from 'react-router'
import { LogOutIcon } from 'lucide-react'
import { listAccounts, logout } from '@imapio/api'
import { AuthShell } from '@imapio/session/auth-shell'
import { BrandLogo } from '@imapio/session/brand-logo'
import { useSession } from '@imapio/session/use-session'
import { Button } from '@imapio/ui/components/button'
import {
  Sidebar,
  SidebarContent,
  SidebarFooter,
  SidebarGroup,
  SidebarGroupContent,
  SidebarHeader,
  SidebarInset,
  SidebarMenu,
  SidebarMenuButton,
  SidebarMenuItem,
  SidebarProvider,
  SidebarTrigger,
  useSidebar,
} from '@imapio/ui/components/sidebar'
import { useT } from '@/i18n'
import { SECTIONS } from '@/section-list'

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

export function AdminShell() {
  const t = useT()
  const { signOut, signingOut } = useSignOut()
  const address = usePrimaryAddress()
  const { pathname } = useLocation()

  return (
    <SidebarProvider className="h-app">
      <CloseMenuOnNavigate />
      <Sidebar>
        <SidebarHeader className="h-pane-bar flex-row items-center border-b px-3">
          <BrandLogo className="text-sm" />
        </SidebarHeader>
        <SidebarContent>
          <SidebarGroup>
            <SidebarGroupContent>
              <SidebarMenu aria-label={t('admin.title')}>
                {SECTIONS.map((section) => (
                  <SidebarMenuItem key={section.path}>
                    <SidebarMenuButton isActive={pathname === `/${section.path}`} render={<NavLink to={`/${section.path}`} />}>
                      <section.icon />
                      <span>{t(section.label)}</span>
                    </SidebarMenuButton>
                  </SidebarMenuItem>
                ))}
              </SidebarMenu>
            </SidebarGroupContent>
          </SidebarGroup>
        </SidebarContent>
        <SidebarFooter className="border-t">
          {address !== null && <p className="truncate px-2 text-sm text-muted-foreground">{address}</p>}
          <Button type="button" variant="ghost" className="justify-start" disabled={signingOut} onClick={signOut}>
            <LogOutIcon data-icon="inline-start" className="rtl:-scale-x-100" />
            {t('admin.signOut')}
          </Button>
        </SidebarFooter>
      </Sidebar>
      <SidebarInset className="min-h-0 overflow-hidden">
        <header className="flex h-pane-bar shrink-0 items-center gap-2 border-b px-3">
          <SidebarTrigger className="md:hidden" />
          <h1 className="text-sm font-semibold">{t('admin.title')}</h1>
        </header>
        <main className="min-h-0 min-w-0 flex-1 overflow-y-auto p-4 sm:p-6">
          <Outlet />
        </main>
      </SidebarInset>
    </SidebarProvider>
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
