/**
 * Holds "Filter mail like this" for one account's mail screen: the rule form, opened over
 * the screen. Whether the account has filters is asked only when the form opens, so a mail
 * screen never sends a request (and never reports a connection problem) for a menu item.
 *
 * The form reads the rules afresh each time it opens and saves the new rule after them, so
 * a change made in Settings since the screen loaded is never overwritten.
 */
import { useMemo, useState, type ReactNode } from 'react'
import { FilterRuleDialog } from '@/components/filter-rule-dialog'
import { useOfflineReason } from '@/context/connection-context'
import { FilterLikeThisContext, type FilterLikeThisValue } from '@/context/filter-like-this-context'
import { useFilters } from '@/hooks/use-filters'
import { useT } from '@/i18n'
import { ApiError } from '@/lib/api'
import type { Rule } from '@eigenpost/api/types'
import { MAX_RULES, ruleFromMessage } from '@/lib/filter-rules'

export function FilterLikeThisProvider({ accountId, children }: { accountId: string; children: ReactNode }) {
  const unavailableReason = useOfflineReason()
  const [rule, setRule] = useState<Rule | null>(null)
  const value = useMemo<FilterLikeThisValue>(
    () => ({ unavailableReason, open: (sender) => setRule(ruleFromMessage({ from: sender })) }),
    [unavailableReason],
  )

  return (
    <FilterLikeThisContext value={value}>
      {children}
      {rule !== null && <NewRuleDialog accountId={accountId} rule={rule} onClose={() => setRule(null)} />}
    </FilterLikeThisContext>
  )
}

/** Mounted only while open, so its rules are read when it opens. */
function NewRuleDialog({ accountId, rule, onClose }: { accountId: string; rule: Rule; onClose: () => void }) {
  const t = useT()
  const filters = useFilters(accountId)

  async function save(next: Rule) {
    if (filters.status === 'not-configured' || filters.status === 'unsupported') {
      throw new ApiError({ status: 0, code: undefined, message: t('notices.unavailable.noFilters') })
    }
    const rules = filters.data?.rules
    if (filters.status !== 'ready' || rules === undefined) {
      throw new ApiError({
        status: 0,
        code: undefined,
        message: filters.error?.message || t('settings.filters.loadFailed'),
      })
    }
    if (rules.length >= MAX_RULES) {
      throw new ApiError({ status: 0, code: undefined, message: t('settings.filters.error.tooManyRules') })
    }
    await filters.save([...rules, next])
  }

  return (
    <FilterRuleDialog
      accountId={accountId}
      open
      onOpenChange={(open) => {
        if (!open) onClose()
      }}
      initial={rule}
      isNew
      extensions={filters.data?.extensions ?? null}
      onSave={save}
    />
  )
}
