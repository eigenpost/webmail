/**
 * `SettingsView` is the account settings page, routed at `/settings/:section` (and
 * `/settings/accounts/:accountId`, that account's row expanded) behind
 * `protected-route.tsx`'s `ProtectedRoute` (any authenticated person — the Recovery
 * tab below is what's administrator-gated, not the route). It's the one destination
 * everything that used to be its own rail icon/`Sheet` now lives behind: full account
 * management (`account-settings-section.tsx`), folder create/rename/delete/subscribe
 * management (`folder-settings-section.tsx` — moved here from a rejected sidebar
 * hover-menu placement, see that file's doc comment), two-factor authentication
 * (`security-settings.tsx`), new-mail notifications
 * (`notification-settings-section.tsx`), trusted senders
 * (`trusted-senders-section.tsx`), assistant connections (`assistants-settings-section.tsx`,
 * absent when the operator turned assistants off), and — for administrators only — the
 * Administration group: the bundled mail server's domains, mailboxes and addresses, brands
 * and sign-in providers (`admin/`), invitations and account recovery (`account-recovery-section.tsx`), gated inline
 * on `session.isAdministrator` (real enforcement stays server-side; this is UX, as the former
 * `/admin` route was). Quick account switching stays in `nav-user.tsx`'s account menu for
 * one-click access without leaving the mailbox — this page is where "everything else"
 * lives, per that split. Appearance, Reading and Actions (`appearance-`, `reading-`,
 * `actions-settings-section.tsx`) are the first tabs. The URL names the section: an unknown one, or Recovery for someone who
 * isn't an administrator, goes to Appearance. On a phone `/settings` is the list of sections and
 * each section page has Back to that list; wider screens send `/settings` to Appearance.
 */
import { Fragment, useEffect, useRef } from 'react'
import { Link, Navigate, useParams } from 'react-router'
import { ArrowLeftIcon, ChevronRightIcon } from 'lucide-react'
import { AccountRecoverySection } from '@/components/account-recovery-section'
import { AddressesSection } from '@/components/admin/addresses-section'
import { BrandSection } from '@/components/admin/brand-section'
import { DomainsSection } from '@/components/admin/domains-section'
import { MailboxesSection } from '@/components/admin/mailboxes-section'
import { ProvidersSection } from '@/components/admin/providers-section'
import { AssistantsSettingsSection } from '@/components/assistants-settings-section'
import { InvitationsSection } from '@/components/invitations-section'
import { ActionsSettingsSection } from '@/components/actions-settings-section'
import { AppearanceSettingsSection } from '@/components/appearance-settings-section'
import { AutoReplySettingsSection } from '@/components/auto-reply-settings-section'
import { FilterSettingsSection } from '@/components/filter-settings-section'
import { AccountSettingsSection } from '@/components/account-settings-section'
import { FolderSettingsSection } from '@/components/folder-settings-section'
import { NotificationSettingsSection } from '@/components/notification-settings-section'
import { ReadingSettingsSection } from '@/components/reading-settings-section'
import { SignaturesSettingsSection } from '@/components/signatures-settings-section'
import { TrustedSendersSection } from '@/components/trusted-senders-section'
import { ContactsSettingsSection } from '@/components/contacts-settings-section'
import { SecuritySettings } from '@/components/security-settings'
import { buttonVariants } from '@imapio/ui/components/button'
import { useAssistants } from '@/hooks/use-assistants'
import { useLayoutMode } from '@/hooks/use-layout-mode'
import { useSession } from '@/hooks/use-session'
import { useT, type TranslationKey } from '@/i18n'
import { cn } from '@imapio/ui/lib/utils'

type SettingsTab =
  | 'appearance'
  | 'reading'
  | 'actions'
  | 'accounts' | 'signatures' | 'auto-reply' | 'filters' | 'folders' | 'notifications' | 'contacts' | 'trusted-senders' | 'security' | 'assistants' | 'recovery' | 'invitations'
  | 'domains' | 'mailboxes' | 'addresses' | 'brand' | 'providers'

type SettingsGroup = 'mail' | 'people' | 'account' | 'app' | 'admin'

// The phone's section list is long enough to need headings; wider screens keep the plain list
// beside the section.
const GROUPS: Array<{ id: SettingsGroup; label: TranslationKey }> = [
  { id: 'mail', label: 'settings.group.mail' },
  { id: 'people', label: 'settings.group.people' },
  { id: 'account', label: 'settings.group.account' },
  { id: 'app', label: 'settings.group.app' },
  { id: 'admin', label: 'settings.group.admin' },
]

export function SettingsView() {
  const { session } = useSession()
  const isAdministrator = session.status === 'authenticated' && session.isAdministrator
  const { section, accountId } = useParams()
  const requested = accountId !== undefined ? 'accounts' : section
  const currentTabRef = useRef<HTMLAnchorElement>(null)
  const phone = useLayoutMode() === 'phone'
  const assistants = useAssistants()
  // Listed once the server has answered with connections, so an install with assistants turned
  // off never shows the tab; opened directly, the section shows while that answer is pending.
  const showAssistants = assistants.data !== null || (!assistants.off && requested === 'assistants')

  const t = useT()

  const tabs: Array<{ id: SettingsTab; label: TranslationKey; group: SettingsGroup }> = [
    { id: 'appearance', label: 'settings.section.appearance', group: 'app' },
    { id: 'reading', label: 'settings.section.reading', group: 'mail' },
    { id: 'actions', label: 'settings.section.actions', group: 'mail' },
    { id: 'accounts', label: 'settings.section.accounts', group: 'account' },
    { id: 'signatures', label: 'settings.section.signatures', group: 'mail' },
    { id: 'auto-reply', label: 'settings.section.autoReply', group: 'mail' },
    { id: 'filters', label: 'settings.section.filters', group: 'mail' },
    { id: 'folders', label: 'settings.section.folders', group: 'mail' },
    { id: 'notifications', label: 'settings.section.notifications', group: 'app' },
    { id: 'contacts', label: 'settings.section.contacts', group: 'people' },
    { id: 'trusted-senders', label: 'settings.section.trustedSenders', group: 'people' },
    { id: 'security', label: 'settings.section.security', group: 'account' },
    ...(showAssistants
      ? [{ id: 'assistants' as const, label: 'settings.section.assistants' as const, group: 'account' as const }]
      : []),
    ...(isAdministrator
      ? [
          { id: 'domains' as const, label: 'settings.section.domains' as const, group: 'admin' as const },
          { id: 'mailboxes' as const, label: 'settings.section.mailboxes' as const, group: 'admin' as const },
          { id: 'addresses' as const, label: 'settings.section.addresses' as const, group: 'admin' as const },
          { id: 'brand' as const, label: 'settings.section.brand' as const, group: 'admin' as const },
          { id: 'providers' as const, label: 'settings.section.providers' as const, group: 'admin' as const },
          { id: 'invitations' as const, label: 'settings.section.invitations' as const, group: 'admin' as const },
          { id: 'recovery' as const, label: 'settings.section.recovery' as const, group: 'admin' as const },
        ]
      : []),
  ]
  const tab = tabs.find((item) => item.id === requested)?.id

  // The open section's tab stays in view in the phone's sideways row.
  useEffect(() => {
    currentTabRef.current?.scrollIntoView({ block: 'nearest', inline: 'nearest' })
  }, [tab])

  // A phone has no room for the section list beside a section, so `/settings` is the list.
  if (phone && requested === undefined) {
    return (
      <div className="flex h-app flex-col">
        <header className="flex items-center gap-3 border-b p-4">
          <Link to="/" className={buttonVariants({ variant: 'ghost', size: 'sm' })}>
            <ArrowLeftIcon className="rtl:-scale-x-100" />
            {t('settings.view.back')}
          </Link>
          <h1 className="text-2xl font-semibold">{t('settings.view.title')}</h1>
        </header>
        <nav className="min-h-0 flex-1 overflow-y-auto pb-2" aria-label={t('settings.view.sections')}>
          {GROUPS.map((group) => {
            const items = tabs.filter((item) => item.group === group.id)
            if (items.length === 0) return null
            const headingId = `settings-group-${group.id}`
            return (
              <section key={group.id} aria-labelledby={headingId}>
                <h2 id={headingId} className="px-4 pt-5 pb-1 text-xs font-medium text-muted-foreground">
                  {t(group.label)}
                </h2>
                <ul>
                  {items.map((item) => (
                    <li key={item.id}>
                      <Link
                        to={`/settings/${item.id}`}
                        className="flex h-12 w-full items-center gap-3 px-4 text-start text-base hover:bg-muted active:bg-muted"
                      >
                        <span className="min-w-0 flex-1 truncate">{t(item.label)}</span>
                        <ChevronRightIcon aria-hidden="true" className="size-4 shrink-0 text-muted-foreground rtl:-scale-x-100" />
                      </Link>
                    </li>
                  ))}
                </ul>
              </section>
            )
          })}
        </nav>
      </div>
    )
  }

  if (tab === undefined) return <Navigate to="/settings/appearance" replace />

  const sections = (
    <main className="min-h-0 min-w-0 flex-1 overflow-y-auto p-4 sm:p-6">
      {tab === 'appearance' && <AppearanceSettingsSection />}
      {tab === 'reading' && <ReadingSettingsSection />}
      {tab === 'actions' && <ActionsSettingsSection />}
      {tab === 'accounts' && <AccountSettingsSection />}
      {tab === 'signatures' && <SignaturesSettingsSection />}
      {tab === 'auto-reply' && <AutoReplySettingsSection />}
      {tab === 'filters' && <FilterSettingsSection />}
      {tab === 'folders' && <FolderSettingsSection />}
      {tab === 'notifications' && <NotificationSettingsSection />}
      {tab === 'contacts' && <ContactsSettingsSection />}
      {tab === 'trusted-senders' && <TrustedSendersSection />}
      {tab === 'security' && <SecuritySettings />}
      {tab === 'assistants' && <AssistantsSettingsSection assistants={assistants} />}
      {tab === 'domains' && isAdministrator && <DomainsSection />}
      {tab === 'mailboxes' && isAdministrator && <MailboxesSection />}
      {tab === 'addresses' && isAdministrator && <AddressesSection />}
      {tab === 'brand' && isAdministrator && <BrandSection />}
      {tab === 'providers' && isAdministrator && <ProvidersSection />}
      {tab === 'invitations' && isAdministrator && <InvitationsSection />}
      {tab === 'recovery' && isAdministrator && <AccountRecoverySection />}
    </main>
  )

  if (phone) {
    const title = tabs.find((item) => item.id === tab)?.label ?? 'settings.view.title'
    // One account's page belongs to Accounts; any other section belongs to the list.
    const back = accountId !== undefined ? '/settings/accounts' : '/settings'
    // Back names where it goes; the section names itself in its own heading, so the title here is
    // for screen readers only and isn't shown twice.
    const backLabel = accountId !== undefined ? (tabs.find((item) => item.id === 'accounts')?.label ?? 'settings.view.title') : 'settings.view.title'
    return (
      <div className="flex h-app flex-col">
        <header className="flex items-center border-b px-2 py-2">
          <Link to={back} className={buttonVariants({ variant: 'ghost', className: 'gap-1 px-2' })}>
            <ArrowLeftIcon className="rtl:-scale-x-100" />
            {t(backLabel)}
          </Link>
          <h1 className="sr-only">{t(title)}</h1>
        </header>
        {sections}
      </div>
    )
  }

  return (
    <div className="flex h-app flex-col">
      <header className="flex items-center gap-3 border-b p-4">
        <Link to="/" className={buttonVariants({ variant: 'ghost', size: 'sm' })}>
          <ArrowLeftIcon className="rtl:-scale-x-100" />
          {t('settings.view.back')}
        </Link>
        <h1 className="text-2xl font-semibold">{t('settings.view.title')}</h1>
      </header>

      <div className="flex min-h-0 flex-1 flex-col md:flex-row">
        {/* Below 768 px the sections are one row that scrolls sideways. */}
        <nav
          className="shrink-0 overflow-x-auto border-b p-2 md:w-max md:min-w-48 md:max-w-64 md:overflow-x-visible md:border-e md:border-b-0 md:p-3"
          aria-label={t('settings.view.sections')}
        >
          <ul className="flex gap-0.5 md:flex-col">
            {tabs.map((item, index) => (
              <Fragment key={item.id}>
              {item.group === 'admin' && tabs[index - 1]?.group !== 'admin' && (
                <li className="hidden px-2.5 text-xs font-medium text-muted-foreground md:mt-3 md:block md:border-t md:pt-3 md:pb-1">
                  {t('settings.group.admin')}
                </li>
              )}
              <li className="shrink-0">
                <Link
                  ref={tab === item.id ? currentTabRef : undefined}
                  to={`/settings/${item.id}`}
                  aria-current={tab === item.id ? 'page' : undefined}
                  className={cn(
                    'block w-full rounded-lg px-2.5 py-1.5 text-start text-sm whitespace-nowrap hover:bg-muted md:whitespace-normal',
                    tab === item.id &&
                      'rounded-s-none bg-selection font-medium text-foreground shadow-[inset_3px_0_0_var(--selection-bar)] rtl:shadow-[inset_-3px_0_0_var(--selection-bar)]',
                  )}
                >
                  {t(item.label)}
                </Link>
              </li>
              </Fragment>
            ))}
          </ul>
        </nav>

        {sections}
      </div>
    </div>
  )
}
