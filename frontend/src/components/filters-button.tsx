/**
 * `FiltersButton` is the icon-rail trigger (see `app-sidebar.tsx`) that owns the
 * `FiltersPanel`'s open/closed state — the one remaining rail icon that opens its own
 * overlay rather than living on `/settings` (`settings-view.tsx`), since it's a mail
 * feature, not an account setting.
 *
 * Per plan.md's amendment constraint, `sieve_not_configured` is an entry-point-level
 * affordance, not a panel-level error: when `useSieveScripts` reports that status for
 * this account, this component renders nothing at all (not a disabled button) so an
 * account without Sieve never shows a broken-looking entry point.
 */
import { useState } from 'react'
import { FilterIcon } from 'lucide-react'
import { FiltersPanel } from '@/components/filters-panel'
import { SidebarMenuButton } from '@/components/ui/sidebar'
import { useSieveScripts } from '@/hooks/use-sieve-scripts'

export interface FiltersButtonProps {
  accountId: string
}

export function FiltersButton({ accountId }: FiltersButtonProps) {
  const [open, setOpen] = useState(false)
  const { status } = useSieveScripts(accountId)

  if (status === 'not-configured') {
    return null
  }

  return (
    <>
      <SidebarMenuButton
        tooltip={{ children: 'Filters', hidden: false }}
        aria-label="Filters"
        onClick={() => setOpen(true)}
        className="size-9 justify-center p-0"
      >
        <FilterIcon />
      </SidebarMenuButton>
      <FiltersPanel accountId={accountId} open={open} onOpenChange={setOpen} />
    </>
  )
}
