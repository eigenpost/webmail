/**
 * One mailbox's page, at `/domains/:domain/mailboxes/:address/:tab`: its address, state and name, the two
 * password actions with Turn off and Delete in the ⋯, previous and next through the domain's mailboxes,
 * how it stands in a band always in view, and three tabs: Addresses, Delivery and Access.
 */
import { useCallback, useState, type ReactNode } from 'react'
import { Link, Navigate, useNavigate, useParams } from 'react-router'
import { listMailboxes } from '@eigenpost/api'
import type { AdminMailbox } from '@eigenpost/api/types'
import { Button } from '@eigenpost/ui/components/button'
import { DropdownMenuItem, DropdownMenuSeparator } from '@eigenpost/ui/components/dropdown-menu'
import { Skeleton } from '@eigenpost/ui/components/skeleton'
import { UnavailableIf } from '@eigenpost/ui/components/unavailable'
import { AdminLoadError, EmptyLine, Page, PageHeader } from '@/sections/admin-shared'
import { RowMenu, UnavailableItem } from '@/data-table'
import { MailboxBadges, MailboxDialogs, SetPasswordLinkDialog } from '@/sections/mailbox-actions'
import { useLinkReason, useMailboxFacts, useResetReason, useTurnOn, type MailboxAction } from '@/sections/mailbox-state'
import { MailboxStatusBand } from '@/sections/mailbox-status'
import { MailboxAccessTab, MailboxAddressesTab, MailboxDeliveryTab, type MailboxTabProps } from '@/sections/mailbox-tabs'
import { PageTabs, StepButtons } from '@/sections/page-parts'
import { domainPath, mailboxPath, useDomains, useRouteDomain } from '@/domains-state'
import { useAdminLoad } from '@/use-admin'
import { useBundled } from '@/app-info-state'
import { useOfflineReason } from '@/offline'
import { useT, type TranslationKey } from '@/i18n'

const TABS: ReadonlyArray<{ path: string; label: TranslationKey; Component: (props: MailboxTabProps) => ReactNode }> = [
  { path: 'addresses', label: 'admin.mailboxes.tab.addresses', Component: MailboxAddressesTab },
  { path: 'delivery', label: 'admin.mailboxes.tab.delivery', Component: MailboxDeliveryTab },
  { path: 'access', label: 'admin.mailboxes.tab.access', Component: MailboxAccessTab },
]

export function MailboxPage() {
  const t = useT()
  const bundled = useBundled()
  const domain = useRouteDomain() ?? ''
  const params = useParams()
  const address = (params.address ?? '').toLowerCase()
  const tab = TABS.find((item) => item.path === params.tab)
  const domains = useDomains()
  const known = domains.data?.some((item) => item.domain === domain)

  if (bundled === false) {
    return (
      <Page width="wide">
        <PageHeader title={address} />
        <p className="text-sm text-muted-foreground">{t('admin.bundledOnly')}</p>
      </Page>
    )
  }
  if (tab === undefined) return <Navigate to={mailboxPath(address, TABS[0]!.path)} replace />
  if (known === false) {
    return (
      <EmptyLine>
        {t('admin.domains.unknown', { domain })}{' '}
        <Link to="/domains" className="underline underline-offset-4">
          {t('admin.section.domains')}
        </Link>
      </EmptyLine>
    )
  }
  // A new mailbox starts afresh: nothing typed or loaded for one shows under another's address.
  return <MailboxView key={address} domain={domain} address={address} tab={tab} />
}

function MailboxView({ domain, address, tab }: { domain: string; address: string; tab: (typeof TABS)[number] }) {
  const t = useT()
  const navigate = useNavigate()
  const offlineReason = useOfflineReason()
  const domains = useDomains()
  const facts = useMailboxFacts(address)
  const { mailbox, detail } = facts
  const loadList = useCallback(() => listMailboxes(domain), [domain])
  const list = useAdminLoad(domain === '' ? null : loadList)
  const [action, setAction] = useState<MailboxAction | null>(null)
  const [sendingLink, setSendingLink] = useState(false)
  const [noSystemMail, setNoSystemMail] = useState(false)
  const linkReason = useLinkReason(mailbox, noSystemMail)
  const resetReason = useResetReason(mailbox)
  const summary: AdminMailbox | null =
    mailbox === null ? null : { address: mailbox.address, addresses: mailbox.addresses, disabled: mailbox.disabled, system: mailbox.system }

  const reloadDetail = detail.reload
  const reloadList = list.reload
  const reloadDomains = domains.reload
  const changed = useCallback(() => {
    reloadDetail()
    reloadList()
    reloadDomains()
  }, [reloadDetail, reloadList, reloadDomains])
  const turnOn = useTurnOn(changed)

  const index = list.data?.findIndex((item) => item.address === address) ?? -1
  const unknown = list.data !== null && index < 0 && mailbox === null
  const step = (offset: number, label: TranslationKey) => {
    const other = index < 0 ? undefined : list.data?.[index + offset]
    return other === undefined ? null : { to: mailboxPath(other.address, tab.path), label: t(label, { address: other.address }) }
  }

  if (unknown) {
    return (
      <EmptyLine>
        {t('admin.mailboxes.unknown', { address })}{' '}
        <Link to={domainPath(domain, 'mailboxes')} className="underline underline-offset-4">
          {t('admin.section.mailboxes')}
        </Link>
      </EmptyLine>
    )
  }

  const Tab = tab.Component
  return (
    <Page width="wide">
      <div className="flex flex-col gap-6">
        <PageHeader
          title={address}
          badges={summary === null ? undefined : <MailboxBadges mailbox={summary} />}
          lead={mailbox?.name || undefined}
          tools={
            <>
              <RowMenu header label={t('admin.actionsFor', { name: address })}>
                {offlineReason !== undefined || summary === null ? (
                  <UnavailableItem reason={offlineReason ?? t('admin.loading')}>{summary?.disabled ? t('admin.turnOn') : t('admin.turnOffEllipsis')}</UnavailableItem>
                ) : summary.disabled ? (
                  <DropdownMenuItem onClick={() => void turnOn(address)}>{t('admin.turnOn')}</DropdownMenuItem>
                ) : (
                  <DropdownMenuItem onClick={() => setAction({ kind: 'turnOff', mailbox: summary })}>{t('admin.turnOffEllipsis')}</DropdownMenuItem>
                )}
                <DropdownMenuSeparator />
                {offlineReason !== undefined || summary === null ? (
                  <UnavailableItem reason={offlineReason ?? t('admin.loading')}>{t('admin.deleteEllipsis')}</UnavailableItem>
                ) : (
                  <DropdownMenuItem variant="destructive" onClick={() => setAction({ kind: 'delete', mailbox: summary })}>
                    {t('admin.deleteEllipsis')}
                  </DropdownMenuItem>
                )}
              </RowMenu>
              <StepButtons previous={step(-1, 'admin.mailboxes.previous')} next={step(1, 'admin.mailboxes.next')} />
            </>
          }
        >
          <UnavailableIf reason={resetReason}>
            <Button type="button" variant="outline" disabled={summary === null} onClick={() => summary !== null && setAction({ kind: 'reset', mailbox: summary })}>
              {t('admin.mailboxes.resetPassword')}
            </Button>
          </UnavailableIf>
          <UnavailableIf reason={linkReason}>
            <Button type="button" variant="outline" disabled={mailbox === null} onClick={() => setSendingLink(true)}>
              {t('admin.mailboxes.sendLink')}
            </Button>
          </UnavailableIf>
        </PageHeader>
        <MailboxStatusBand address={address} facts={facts} />
      </div>

      <div className="flex flex-col gap-6">
        <PageTabs
          label={t('admin.mailboxes.tabsOf', { address })}
          tabs={TABS.map((item) => ({ to: mailboxPath(address, item.path), label: t(item.label) }))}
        />
        {detail.error !== null && <AdminLoadError error={detail.error} fallback="admin.mailboxes.detailFailed" onRetry={detail.reload} />}
        {mailbox === null && detail.error === null && (
          <div className="flex flex-col gap-3" role="status">
            <span className="sr-only">{t('admin.loading')}</span>
            <Skeleton className="h-6 w-48" />
            <Skeleton className="h-32 w-full max-w-3xl" />
          </div>
        )}
        {mailbox !== null && (
          <Tab
            mailbox={mailbox}
            facts={facts}
            linkReason={linkReason}
            onChanged={changed}
            onAct={setAction}
            onSendLink={() => setSendingLink(true)}
          />
        )}
      </div>

      <SetPasswordLinkDialog open={sendingLink} address={address} onUnsupported={() => setNoSystemMail(true)} onClose={() => setSendingLink(false)} />
      <MailboxDialogs
        action={action}
        onClose={() => setAction(null)}
        onDone={changed}
        onDeleted={() => void navigate(domainPath(domain, 'mailboxes'), { replace: true })}
      />
    </Page>
  )
}
