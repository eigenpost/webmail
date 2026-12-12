/**
 * An account's Filters (Settings → the account → Filters): its server-side filter scripts
 * (`FiltersPanel`). On an account whose filters its provider manages (Google, Microsoft), or whose
 * mail server has none, New filter shows disabled with that reason, and its server is never asked.
 */
import { PlusIcon } from 'lucide-react'
import { FiltersPanel } from '@/components/filters-panel'
import { Unavailable } from '@eigenpost/ui/components/unavailable'
import { Button } from '@eigenpost/ui/components/button'
import type { AccountListItem } from '@eigenpost/api/types'
import { featureOffText } from '@/lib/provider-features'
import { useT } from '@/i18n'

export function FilterSettingsSection({ account }: { account: AccountListItem }) {
  const t = useT()
  const offReason = featureOffText(account, 'filters', t)

  if (offReason !== null) {
    return (
      <div className="flex flex-col items-start gap-2">
        <Unavailable reason={offReason}>
          <Button type="button" variant="outline">
            <PlusIcon data-icon="inline-start" />
            {t('settings.filters.new')}
          </Button>
        </Unavailable>
        <p aria-hidden="true" className="text-xs text-muted-foreground">
          {offReason}
        </p>
      </div>
    )
  }
  return <FiltersPanel key={account.id} accountId={account.id} />
}
