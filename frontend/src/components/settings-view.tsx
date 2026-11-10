/**
 * `SettingsView` is the account settings page, routed at `/settings/:section` (and
 * `/settings/accounts/:accountId`, that account's row expanded; spec 020 R9/R10) behind
 * `protected-route.tsx`'s `ProtectedRoute` (any authenticated person — the Recovery
 * tab below is what's administrator-gated, not the route). It's the one destination
 * everything that used to be its own rail icon/`Sheet` now lives behind: full account
 * management (`account-settings-section.tsx`), folder create/rename/delete/subscribe
 * management (`folder-settings-section.tsx` — moved here from a rejected sidebar
 * hover-menu placement, see that file's doc comment), two-factor authentication
 * (`security-settings.tsx`), new-mail notifications
 * (`notification-settings-section.tsx`, spec 014), trusted senders
 * (`trusted-senders-section.tsx`, spec 017), and — for administrators only — account recovery
 * (`account-recovery-section.tsx`), gated inline on `session.isAdministrator` (real
 * enforcement stays server-side; this is UX, matching the former `/admin` route's
 * FR-019 comment). Quick account switching stays in `nav-user.tsx`'s account menu for
 * one-click access without leaving the mailbox — this page is where "everything else"
 * lives, per that split. Appearance, Reading and Actions (`appearance-`, `reading-`,
 * `actions-settings-section.tsx`, spec 020) are the first tabs. The URL names the section: an unknown one, or Recovery for someone who
 * isn't an administrator, goes to Appearance.
 */
import { useEffect, useRef } from 'react'
import { Link, Navigate, useParams } from 'react-router'
import { ArrowLeftIcon } from 'lucide-react'
import { AccountRecoverySection } from '@/components/account-recovery-section'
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
import { buttonVariants } from '@/components/ui/button'
import { useSession } from '@/hooks/use-session'
import { cn } from '@/lib/utils'

type SettingsTab =
  | 'appearance'
  | 'reading'
  | 'actions'
  | 'accounts' | 'signatures' | 'auto-reply' | 'filters' | 'folders' | 'notifications' | 'contacts' | 'trusted-senders' | 'security' | 'recovery' | 'invitations'

export function SettingsView() {
  const { session } = useSession()
  const isAdministrator = session.status === 'authenticated' && session.isAdministrator
  const { section, accountId } = useParams()
  const requested = accountId !== undefined ? 'accounts' : section
  const currentTabRef = useRef<HTMLAnchorElement>(null)

  const tabs: Array<{ id: SettingsTab; label: string }> = [
    { id: 'appearance', label: 'Appearance' },
    { id: 'reading', label: 'Reading' },
    { id: 'actions', label: 'Actions' },
    { id: 'accounts', label: 'Accounts' },
    { id: 'signatures', label: 'Signatures' },
    { id: 'auto-reply', label: 'Auto-reply' },
    { id: 'filters', label: 'Filters' },
    { id: 'folders', label: 'Folders' },
    { id: 'notifications', label: 'Notifications' },
    { id: 'contacts', label: 'Contacts' },
    { id: 'trusted-senders', label: 'Trusted senders' },
    { id: 'security', label: 'Security' },
    ...(isAdministrator
      ? [
          { id: 'invitations' as const, label: 'Invitations' },
          { id: 'recovery' as const, label: 'Recovery' },
        ]
      : []),
  ]
  const tab = tabs.find((t) => t.id === requested)?.id

  // The open section's tab stays in view in the phone's sideways row.
  useEffect(() => {
    currentTabRef.current?.scrollIntoView({ block: 'nearest', inline: 'nearest' })
  }, [tab])

  if (tab === undefined) return <Navigate to="/settings/appearance" replace />

  return (
    <div className="flex h-app flex-col">
      <header className="flex items-center gap-3 border-b p-4">
        <Link to="/" className={buttonVariants({ variant: 'ghost', size: 'sm' })}>
          <ArrowLeftIcon />
          Back to Mail
        </Link>
        <h1 className="text-2xl font-semibold">Settings</h1>
      </header>

      <div className="flex min-h-0 flex-1 flex-col md:flex-row">
        {/* Below 768 px the sections are one row that scrolls sideways. */}
        <nav
          className="shrink-0 overflow-x-auto border-b p-2 md:w-48 md:overflow-x-visible md:border-r md:border-b-0 md:p-3"
          aria-label="Settings sections"
        >
          <ul className="flex gap-0.5 md:flex-col">
            {tabs.map((t) => (
              <li key={t.id} className="shrink-0">
                <Link
                  ref={tab === t.id ? currentTabRef : undefined}
                  to={`/settings/${t.id}`}
                  aria-current={tab === t.id ? 'page' : undefined}
                  className={cn(
                    'block w-full rounded-lg px-2.5 py-1.5 text-left text-sm whitespace-nowrap hover:bg-muted',
                    tab === t.id &&
                      'rounded-l-none bg-selection font-medium text-foreground shadow-[inset_3px_0_0_var(--selection-bar)]',
                  )}
                >
                  {t.label}
                </Link>
              </li>
            ))}
          </ul>
        </nav>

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
          {tab === 'invitations' && isAdministrator && <InvitationsSection />}
          {tab === 'recovery' && isAdministrator && <AccountRecoverySection />}
        </main>
      </div>
    </div>
  )
}
