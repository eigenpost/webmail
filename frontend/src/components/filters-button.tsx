/**
 * `FiltersButton` is the rail entry (see `app-sidebar.tsx`) that owns the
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
import { RAIL_BUTTON, useIconRail } from '@/hooks/use-icon-rail'
import { useSieveScripts } from '@/hooks/use-sieve-scripts'

export interface FiltersButtonProps {
  accountId: string
  /** Opens a panel the caller renders itself (outside the phone's sheet, which
   * unmounts its content on close); without it the button owns its panel. */
  onOpen?: () => void
}

export function FiltersButton({ accountId, onOpen }: FiltersButtonProps) {
  const [open, setOpen] = useState(false)
  const { status } = useSieveScripts(accountId)
  const iconOnly = useIconRail()

  if (status === 'not-configured') {
    return null
  }

  return (
    <>
      <SidebarMenuButton
        tooltip={{ children: 'Filters', hidden: !iconOnly }}
        aria-label="Filters"
        onClick={() => (onOpen ? onOpen() : setOpen(true))}
        className={RAIL_BUTTON}
      >
        <FilterIcon />
        {!iconOnly && <span>Filters</span>}
      </SidebarMenuButton>
      {!onOpen && <FiltersPanel accountId={accountId} open={open} onOpenChange={setOpen} />}
    </>
  )
}
