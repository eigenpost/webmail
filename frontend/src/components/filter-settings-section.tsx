/**
 * Settings → Filters: one account's server-side filter scripts (`FiltersPanel`), moved
 * here from the sidebar, which kept them a click from every mail screen though few people
 * ever set one up. The account is picked as in Auto-reply: the shown mailbox's account,
 * else the primary. On an account whose filters its provider manages (Google, Microsoft) the
 * controls show disabled with that reason, and its server is never asked.
 */
import { useId, useState } from 'react'
import { PlusIcon } from 'lucide-react'
import { FiltersPanel } from '@/components/filters-panel'
import { Unavailable } from '@/components/unavailable'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { useAccounts } from '@/hooks/use-accounts'
import { useSession } from '@/hooks/use-session'
import { accountAddress } from '@/lib/account-address'
import { accountProvider, managedAtText } from '@/lib/provider-sign-in'
import { useT } from '@/i18n'

export function FilterSettingsSection() {
  const t = useT()
  const { activeAccountId } = useSession()
  const { data: accounts, error: accountsError } = useAccounts()
  const [pickedAccountId, setPickedAccountId] = useState<string | null>(null)
  const accountId =
    (pickedAccountId !== null && accounts?.some((a) => a.id === pickedAccountId) ? pickedAccountId : null) ??
    activeAccountId ??
    accounts?.find((a) => a.isPrimary)?.id ??
    accounts?.[0]?.id ??
    ''
  const formId = useId()
  const account = accounts?.find((a) => a.id === accountId)
  const managedAt = account !== undefined && account.features?.filters === false ? accountProvider(account) : null

  return (
    <div className="flex flex-col gap-4">
      <header className="flex flex-col gap-0.5">
        <h2 className="text-lg font-semibold">{t('settings.section.filters')}</h2>
        <p className="text-xs text-muted-foreground">{t('settings.filters.description')}</p>
      </header>

      {accounts && accounts.length > 1 && (
        <div className="flex max-w-lg flex-col gap-1.5">
          <Label htmlFor={`${formId}-account`}>{t('settings.shared.account')}</Label>
          <Select
            value={accountId}
            onValueChange={(value) => {
              if (value) setPickedAccountId(value)
            }}
            items={accounts.map((account) => ({ value: account.id, label: accountAddress(account) }))}
          >
            <SelectTrigger id={`${formId}-account`} className="w-full">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {accounts.map((account) => (
                <SelectItem key={account.id} value={account.id}>
                  <span className="truncate">{accountAddress(account)}</span>
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>
      )}

      {!accountId && accountsError && (
        <div role="alert" className="max-w-lg rounded-lg bg-destructive/10 p-3 text-sm text-destructive">
          {accountsError.message}
        </div>
      )}

      {managedAt !== null && (
        <div className="flex max-w-2xl flex-col items-start gap-2">
          <Unavailable reason={managedAtText(managedAt, t)}>
            <Button type="button" variant="outline">
              <PlusIcon data-icon="inline-start" />
              {t('settings.filters.new')}
            </Button>
          </Unavailable>
          <p aria-hidden="true" className="text-xs text-muted-foreground">
            {managedAtText(managedAt, t)}
          </p>
        </div>
      )}

      {accountId && managedAt === null && <FiltersPanel key={accountId} accountId={accountId} />}
    </div>
  )
}
