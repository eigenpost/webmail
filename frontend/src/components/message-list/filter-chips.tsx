/** The filters that are on, one removable chip each, under the search field. */
import { XIcon } from 'lucide-react'
import type { SearchFilters } from '@eigenpost/api/types'
import { Button } from '@eigenpost/ui/components/button'
import { useLayoutMode } from '@/hooks/use-layout-mode'
import { useT } from '@/i18n'
import { formatDayRange, formatShortDay } from '@eigenpost/i18n/format-date'
import { hasFilters } from '@/lib/mail-route'
import { dateChoiceOf, patchFilters } from './filter-values'

/** Stands in for a value while its phrase is translated, so the value can be put back isolated. */
const VALUE_SLOT = ''

interface Chip {
  key: string
  /** The chip's text as a phrase, with `value` (mail text, in its own direction) at `VALUE_SLOT`. */
  phrase: string
  value?: string
  remove: Partial<SearchFilters>
}

export function FilterChips({
  filters,
  onChange,
}: {
  filters: SearchFilters | undefined
  onChange: (next: SearchFilters | undefined) => void
}) {
  const t = useT()
  const phone = useLayoutMode() === 'phone'
  if (!hasFilters(filters)) return null

  const chips: Chip[] = []
  if (filters.unread) chips.push({ key: 'unread', phrase: t('list.filters.unread'), remove: { unread: false } })
  if (filters.flagged) chips.push({ key: 'flagged', phrase: t('list.filters.flagged'), remove: { flagged: false } })
  if (filters.attachments) {
    chips.push({ key: 'attachments', phrase: t('list.filters.attachments'), remove: { attachments: false } })
  }
  if (filters.from) {
    chips.push({ key: 'from', phrase: t('list.filters.chipFrom', { text: VALUE_SLOT }), value: filters.from, remove: { from: '' } })
  }
  if (filters.to) {
    chips.push({ key: 'to', phrase: t('list.filters.chipTo', { text: VALUE_SLOT }), value: filters.to, remove: { to: '' } })
  }
  if (filters.since || filters.until) {
    chips.push({ key: 'date', phrase: dateLabel(filters, t), remove: { since: '', until: '' } })
  }
  if (filters.largerMb) {
    chips.push({ key: 'size', phrase: t('list.filters.larger', { size: filters.largerMb }), remove: { largerMb: 0 } })
  }

  const clear = (
    <Button
      type="button"
      variant="ghost"
      size="xs"
      className="shrink-0 text-muted-foreground hover:text-foreground"
      aria-label={t('list.filters.clearAll')}
      onClick={() => onChange(undefined)}
    >
      {t('list.filters.clear')}
    </Button>
  )

  return (
    // On a phone the chips keep to one line that scrolls sideways, with Clear held at its end,
    // so several filters don't push the list down the screen.
    <div className={phone ? 'flex min-w-0 items-center gap-1.5' : undefined}>
    <ul
      className={
        phone
          ? 'flex min-w-0 flex-1 items-center gap-1.5 overflow-x-auto [scrollbar-width:none]'
          : 'flex flex-wrap items-center gap-1.5'
      }
      aria-label={t('list.filters.active')}
    >
      {chips.map((chip) => {
        const [before, ...after] = chip.phrase.split(VALUE_SLOT)
        const text = chip.value === undefined ? chip.phrase : before + chip.value + after.join(chip.value)
        return (
          <li
            key={chip.key}
            className="inline-flex h-6 max-w-full min-w-0 shrink-0 items-center gap-0.5 rounded-full border bg-muted/40 ps-2.5 text-xs pointer-coarse:h-9"
          >
            <span className="truncate" title={chip.value === undefined ? undefined : text}>
              {chip.value === undefined ? (
                chip.phrase
              ) : (
                <>
                  {before}
                  <bdi>{chip.value}</bdi>
                  {after.join(chip.value)}
                </>
              )}
            </span>
            <Button
              type="button"
              variant="ghost"
              size="icon-xs"
              aria-label={t('list.filters.remove', { filter: text })}
              className="rounded-full text-muted-foreground hover:text-foreground"
              onClick={() => onChange(patchFilters(filters, chip.remove))}
            >
              <XIcon />
            </Button>
          </li>
        )
      })}
      {!phone && <li>{clear}</li>}
    </ul>
    {phone && clear}
    </div>
  )
}

/** The date chip: a preset's name while its days are still today's, else the days themselves. */
function dateLabel(filters: SearchFilters, t: ReturnType<typeof useT>): string {
  const choice = dateChoiceOf(filters)
  if (choice === 'today') return t('list.filters.today')
  if (choice === 'last7') return t('list.filters.last7')
  if (choice === 'last30') return t('list.filters.last30')
  if (filters.since && filters.until) return formatDayRange(filters.since, filters.until)
  if (filters.since) return t('list.filters.since', { date: formatShortDay(filters.since) })
  return t('list.filters.until', { date: formatShortDay(filters.until ?? '') })
}
