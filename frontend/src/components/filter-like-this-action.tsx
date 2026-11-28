/** "Filter mail like this" as a message action, for the message's More and right-click menus. */
import { ListFilterIcon } from 'lucide-react'
import { paneCommand, type PaneAction } from '@/components/pane-action'
import { useFilterLikeThis } from '@/context/filter-like-this-context'
import { useT } from '@/i18n'

/** The action for mail from `sender`; `null` outside a mail screen or without a sender address. */
export function useFilterLikeThisAction(sender: { email: string } | null | undefined): PaneAction | null {
  const t = useT()
  const filterLikeThis = useFilterLikeThis()
  const email = sender?.email.trim() ?? ''
  if (filterLikeThis === null || email === '') return null
  return paneCommand('filterLike', t('reading.actions.filterLike'), <ListFilterIcon />, () => filterLikeThis.open({ email }), {
    unavailableReason: filterLikeThis.unavailableReason,
  })
}
