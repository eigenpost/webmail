/**
 * Settings: eight pages for the person, whatever account they read (`/settings/<page>`), then one
 * page for each account (`/settings/accounts/<id>`) whose rows open that account's own pages
 * (`/settings/accounts/<id>/<page>`). A list beside the page, with "Find a setting" on top, leads to
 * all of them; on a phone that list is the first screen and each page has Back.
 *
 * The addresses of the pages Settings had before forward to where those settings went: Auto-reply,
 * Filters, Junk, Folders and Accounts to the account in use. Assistants is only listed when the
 * operator has them on.
 */
import { useEffect, useRef, useState, type ReactNode } from 'react'
import { Link, Navigate, useLocation, useNavigate, useParams } from 'react-router'
import { ArrowLeftIcon } from 'lucide-react'
import { AddAccountDialog } from '@/components/add-account-dialog'
import { AccountPage, AccountSubPage } from '@/components/settings/account-page'
import { SettingsNav } from '@/components/settings/settings-nav'
import { AssistantsSettingsSection } from '@/components/assistants-settings-section'
import { CalendarSettingsSection } from '@/components/calendar-settings-section'
import { ContactsSettingsSection } from '@/components/contacts-settings-section'
import { GeneralSettingsSection } from '@/components/general-settings-section'
import { NotificationSettingsSection } from '@/components/notification-settings-section'
import { ReadingSettingsSection } from '@/components/reading-settings-section'
import { SecuritySettings } from '@/components/security-settings'
import { WritingSettingsSection } from '@/components/writing-settings-section'
import { buttonVariants } from '@eigenpost/ui/components/button'
import { cn } from '@eigenpost/ui/lib/utils'
import { Skeleton } from '@eigenpost/ui/components/skeleton'
import type { AccountListItem } from '@eigenpost/api/types'
import { useAccounts, type UseAccountsResult } from '@/hooks/use-accounts'
import { useAssistants, type UseAssistantsResult } from '@/hooks/use-assistants'
import { useLayoutMode } from '@/hooks/use-layout-mode'
import { useSession } from '@/hooks/use-session'
import { accountAddress } from '@/lib/account-address'
import {
  ACCOUNT_PAGE_LABEL,
  accountPath,
  isAccountPage,
  isSettingsPage,
  MOVED_PAGES,
  MOVED_TO_ACCOUNT,
  PAGE_LABEL,
  SETTINGS_PAGES,
  type AccountPageId,
  type SettingsPageId,
} from '@/lib/settings-index'
import { useT } from '@/i18n'

export function SettingsView() {
  const t = useT()
  const { section, accountId, page } = useParams()
  const { search, pathname, hash } = useLocation()
  const scroller = useRef<HTMLDivElement>(null)
  // On a computer the list and the page scroll as one; a new page starts at its top, unless the
  // address names a row to scroll to.
  useEffect(() => {
    if (hash === '') scroller.current?.scrollTo(0, 0)
  }, [pathname, hash])
  const navigate = useNavigate()
  // Escape leaves Settings for the mail, as Back to Mail does, once nothing else is open to close: a
  // dialog, a menu or a field keeps it (the search clears itself on its own Escape).
  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      if (event.key !== 'Escape' || event.defaultPrevented || event.altKey || event.ctrlKey || event.metaKey || event.shiftKey) return
      const target = event.target
      if (target instanceof HTMLElement && target.closest('input, textarea, select, [contenteditable="true"]')) return
      if (document.querySelector('[role="dialog"], [role="alertdialog"], [role="menu"], [role="listbox"]')) return
      void navigate('/')
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [navigate])
  const phone = useLayoutMode() === 'phone'
  const accounts = useAccounts()
  const { setActiveAccountId } = useSession()
  const assistants = useAssistants()
  const [adding, setAdding] = useState(false)
  // Listed once the server has answered with connections, so an install with assistants turned off
  // never shows the page; opened directly, it shows while that answer is pending.
  const showAssistants = assistants.data !== null || (!assistants.off && section === 'assistants')
  const pages = showAssistants ? SETTINGS_PAGES : SETTINGS_PAGES.filter((id) => id !== 'assistants')

  const addDialog = (
    <AddAccountDialog
      open={adding}
      onOpenChange={setAdding}
      onAdded={(account) => {
        accounts.refetch()
        setActiveAccountId(account.id)
        void navigate(accountPath(account.id))
      }}
    />
  )

  const nav = (current?: { page: SettingsPageId } | { accountId: string }) => (
    <SettingsNav
      pages={pages}
      current={current}
      accounts={accounts.data}
      accountsError={accounts.error}
      onRetryAccounts={accounts.refetch}
      onAddAccount={() => setAdding(true)}
      phone={phone}
    />
  )

  // Where an address leads, before anything is drawn.
  if (accountId === undefined && section !== undefined && !isSettingsPage(section)) {
    const moved = MOVED_PAGES[section]
    if (moved !== undefined) return <Navigate to={moved.includes('#') ? moved : moved + search} replace />
    const toAccount = MOVED_TO_ACCOUNT[section]
    if (toAccount !== undefined) return <ToAccountInUse page={toAccount ?? undefined} accounts={accounts} />
    return <Navigate to={phone ? '/settings' : '/settings/general'} replace />
  }
  if (section === 'assistants' && !showAssistants) return <Navigate to="/settings/general" replace />
  if (accountId !== undefined && page !== undefined && !isAccountPage(page)) {
    return <Navigate to={accountPath(accountId)} replace />
  }

  // A phone has no room for the list beside a page, so `/settings` is the list.
  if (section === undefined && accountId === undefined) {
    if (!phone) return <Navigate to="/settings/general" replace />
    return (
      <Frame title={t('settings.view.title')} back={{ to: '/', label: t('settings.view.back') }} titleShown>
        <div className="min-h-0 flex-1 overflow-y-auto">{nav()}</div>
        {addDialog}
      </Frame>
    )
  }

  const account = accountId === undefined ? undefined : accounts.data?.find((entry) => entry.id === accountId)
  if (accountId !== undefined && accounts.data !== null && account === undefined) {
    return <Navigate to={phone ? '/settings' : '/settings/general'} replace />
  }
  const accountPage = isAccountPage(page) ? page : undefined

  // A new page starts at its top.
  const main = (
    <main
      key={`${section ?? ''}/${accountId ?? ''}/${page ?? ''}`}
      // Each page arrives with a short fade and a 4px rise, so the eye follows the change to the page
      // while the list beside it stays still; with less motion asked for it simply appears.
      className={cn(
        'animate-in fade-in-0 slide-in-from-bottom-1 duration-(--motion-base) ease-motion',
        phone ? 'min-h-0 min-w-0 flex-1 overflow-y-auto px-4 py-6 sm:px-8' : 'min-w-0 flex-1 px-8 py-6 lg:py-10',
      )}
    >
      <PageContent
        section={isSettingsPage(section) ? section : undefined}
        account={account}
        accountPage={accountPage}
        accounts={accounts}
        assistants={assistants}
        phone={phone}
      />
    </main>
  )

  if (phone) {
    const title =
      account !== undefined
        ? accountPage === undefined
          ? accountAddress(account)
          : t(ACCOUNT_PAGE_LABEL[accountPage])
        : isSettingsPage(section)
          ? t(PAGE_LABEL[section])
          : t('settings.view.title')
    // Back names where it goes: an account's own page goes back to the account.
    const back =
      account !== undefined && accountPage !== undefined
        ? { to: accountPath(account.id), label: accountAddress(account) }
        : { to: '/settings', label: t('settings.view.title') }
    return (
      <Frame title={title} back={back}>
        {main}
        {addDialog}
      </Frame>
    )
  }

  return (
    <Frame back={{ to: '/', label: t('settings.view.back') }} centred>
      {/* The list and the page sit together in the middle of a wide screen, as one block; the list
          stays in view (one screen tall, `cqh` of the scroller) while the page scrolls, and the
          scrollbar stays at the window's edge. */}
      <div ref={scroller} className="min-h-0 flex-1 overflow-y-auto [container-type:size] [scrollbar-gutter:stable]">
        <div className="mx-auto flex min-h-full max-w-5xl xl:max-w-[79.5rem]">
          <div className="sticky top-0 h-[100cqh] w-64 shrink-0 overflow-y-auto border-e lg:w-72">
            {/* The screen's heading heads its own list, level with each page's title beside it. */}
            <h1 className="px-3.5 pt-6 text-xl font-semibold lg:pt-10">{t('settings.view.title')}</h1>
            {nav(accountId !== undefined ? { accountId } : isSettingsPage(section) ? { page: section } : undefined)}
          </div>
          {main}
        </div>
      </div>
      {addDialog}
    </Frame>
  )
}

function Frame({
  title,
  back,
  titleShown = false,
  centred = false,
  children,
}: {
  /** Left out when the screen shows its heading itself (beside the list, on a computer). */
  title?: string
  back: { to: string; label: string }
  /** Shown beside Back; otherwise the page names itself and the title is for screen readers. */
  titleShown?: boolean
  /** The bar's contents line up with the centred list and page under it; its line runs the full width. */
  centred?: boolean
  children: ReactNode
}) {
  return (
    <div className="flex h-app flex-col">
      <header className="flex h-pane-bar shrink-0 items-center overflow-hidden border-b px-2 [scrollbar-gutter:stable] sm:px-3">
        <div className={cn('flex min-w-0 flex-1 items-center gap-2', centred && 'mx-auto max-w-5xl px-1.5 xl:max-w-[79.5rem]')}>
          <Link to={back.to} className={buttonVariants({ variant: 'ghost', size: 'sm', className: 'min-w-0 gap-1 px-2' })}>
            <ArrowLeftIcon className="rtl:-scale-x-100" />
            <span className="truncate">{back.label}</span>
          </Link>
          {title !== undefined && <h1 className={titleShown ? 'truncate text-base font-semibold' : 'sr-only'}>{title}</h1>}
        </div>
      </header>
      {children}
    </div>
  )
}

function PageContent({
  section,
  account,
  accountPage,
  accounts,
  assistants,
  phone,
}: {
  section: SettingsPageId | undefined
  account: AccountListItem | undefined
  accountPage: AccountPageId | undefined
  accounts: UseAccountsResult
  assistants: UseAssistantsResult
  phone: boolean
}) {
  if (section === undefined) {
    if (account === undefined) return <PageSkeleton />
    if (accountPage !== undefined) return <AccountSubPage account={account} page={accountPage} backShown={!phone} />
    return <AccountPage account={account} accounts={accounts.data ?? [account]} onChanged={accounts.refetch} />
  }
  switch (section) {
    case 'general':
      return <GeneralSettingsSection />
    case 'reading':
      return <ReadingSettingsSection />
    case 'writing':
      return <WritingSettingsSection />
    case 'notifications':
      return <NotificationSettingsSection />
    case 'calendar':
      return <CalendarSettingsSection />
    case 'contacts':
      return <ContactsSettingsSection />
    case 'security':
      return <SecuritySettings />
    case 'assistants':
      return <AssistantsSettingsSection assistants={assistants} />
  }
}

function PageSkeleton() {
  const t = useT()
  return (
    <div className="flex w-full max-w-2xl xl:max-w-[57.5rem] flex-col gap-6" role="status">
      <span className="sr-only">{t('common.loading')}</span>
      <Skeleton className="h-7 w-48" />
      <Skeleton className="h-40 rounded-xl" />
    </div>
  )
}

/**
 * An old address that named a page every account had: the account in use's page, or its own page
 * there. The address's `?` part goes along, for a provider's sign-in coming back.
 */
function ToAccountInUse({ page, accounts }: { page: AccountPageId | undefined; accounts: UseAccountsResult }) {
  const t = useT()
  const { search } = useLocation()
  const { activeAccountId } = useSession()
  const list = accounts.data
  if (list === null) {
    if (accounts.error === null) return <PageSkeleton />
    return (
      <div className="flex h-app items-center justify-center p-6">
        <p role="alert" className="text-sm text-destructive">
          {accounts.error.message || t('settings.notifications.accountsLoadFailed')}
        </p>
      </div>
    )
  }
  const account = list.find((entry) => entry.id === activeAccountId) ?? list.find((entry) => entry.isPrimary) ?? list[0]
  if (account === undefined) return <Navigate to="/settings" replace />
  return <Navigate to={accountPath(account.id, page) + search} replace />
}
