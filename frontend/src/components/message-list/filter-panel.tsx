/** The list's Filter button and the panel it opens: a popover beside the search field, or a sheet
 * from the bottom on a phone, where a popover would be cramped. */
import { useId, useImperativeHandle, useState, type KeyboardEvent, type Ref } from 'react'
import { CornerDownLeftIcon, FilterIcon } from 'lucide-react'
import type { SearchFilters } from '@eigenpost/api/types'
import { Button } from '@eigenpost/ui/components/button'
import { Input } from '@eigenpost/ui/components/input'
import { Label } from '@eigenpost/ui/components/label'
import { Popover, PopoverContent, PopoverTrigger } from '@eigenpost/ui/components/popover'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@eigenpost/ui/components/select'
import { Sheet, SheetContent, SheetHeader, SheetTitle } from '@eigenpost/ui/components/sheet'
import { Switch } from '@eigenpost/ui/components/switch'
import { Toggle } from '@eigenpost/ui/components/toggle'
import { Tooltip, TooltipContent, TooltipTrigger } from '@eigenpost/ui/components/tooltip'
import { Unavailable } from '@eigenpost/ui/components/unavailable'
import { useLayoutMode } from '@/hooks/use-layout-mode'
import { useT } from '@/i18n'
import { filterCount, filterText, MAX_FILTER_TEXT } from '@/lib/mail-route'
import { dateChoiceOf, patchFilters, presetRange, type DateChoice } from './filter-values'

/** The size choices, in MB; 0 is any size. */
const SIZES = [0, 1, 5, 10, 25] as const

export interface FilterPanelProps {
  filters: SearchFilters | undefined
  onChange: (next: SearchFilters | undefined) => void
  /** Set offline: the button shows unavailable with this reason. */
  unavailableReason?: string
  /** Opens the panel from elsewhere: the keyboard shortcut. */
  handleRef?: Ref<FilterPanelHandle>
}

export interface FilterPanelHandle {
  open: () => void
}

export function FilterPanel({ filters, onChange, unavailableReason, handleRef }: FilterPanelProps) {
  const t = useT()
  const phone = useLayoutMode() === 'phone'
  const [open, setOpen] = useState(false)
  // The address fields apply on Enter or on closing, not per keystroke: each change is a search.
  const [drafts, setDrafts] = useState({ from: '', to: '' })
  const count = filterCount(filters)
  const label = count > 0 ? t('list.filters.buttonCount', { count }) : t('list.filters.button')

  function openPanel() {
    setDrafts({ from: filters?.from ?? '', to: filters?.to ?? '' })
    setOpen(true)
  }
  useImperativeHandle(handleRef, () => ({
    open: () => {
      if (unavailableReason === undefined) openPanel()
    },
  }))
  function commitDrafts() {
    const from = filterText(drafts.from)
    const to = filterText(drafts.to)
    if (from !== filters?.from || to !== filters?.to) onChange(patchFilters(filters, { from: from ?? '', to: to ?? '' }))
  }
  function changeOpen(next: boolean) {
    if (next) {
      openPanel()
      return
    }
    commitDrafts()
    setOpen(false)
  }

  const button = (onClick?: () => void) => (
    <Button type="button" variant="ghost" size="icon" aria-label={label} className="relative shrink-0" onClick={onClick}>
      <FilterIcon />
      {count > 0 && (
        <span
          aria-hidden="true"
          className="absolute -top-0.5 -end-0.5 flex h-4 min-w-4 items-center justify-center rounded-full bg-primary px-1 text-[0.625rem] font-medium leading-none text-primary-foreground tabular-nums pointer-coarse:top-1 pointer-coarse:end-1"
        >
          {count}
        </span>
      )}
    </Button>
  )

  if (unavailableReason !== undefined) return <Unavailable reason={unavailableReason}>{button()}</Unavailable>

  const form = (
    <FilterForm
      filters={filters}
      onChange={onChange}
      drafts={drafts}
      setDrafts={setDrafts}
      onCommitText={commitDrafts}
    />
  )

  if (phone) {
    return (
      <>
        {/* No tooltip: a touch screen has no hover to show it. */}
        {button(openPanel)}
        <Sheet open={open} onOpenChange={changeOpen}>
          <SheetContent side="bottom" className="motion-fade max-h-[85svh] gap-0 overflow-y-auto">
            <SheetHeader className="pb-0">
              <SheetTitle>{t('list.filters.title')}</SheetTitle>
            </SheetHeader>
            <div className="p-4">{form}</div>
            {/* Closing is what applies typed text, so the way out sits under the thumb and says so. */}
            <div className="sticky bottom-0 mt-auto border-t bg-background p-4 pb-[max(1rem,env(safe-area-inset-bottom))]">
              <Button type="button" className="w-full" onClick={() => changeOpen(false)}>
                {t('list.filters.done')}
              </Button>
            </div>
          </SheetContent>
        </Sheet>
      </>
    )
  }

  return (
    <Popover open={open} onOpenChange={changeOpen}>
      <Tooltip>
        <TooltipTrigger render={<PopoverTrigger render={button()} />} />
        <TooltipContent>{t('list.filters.button')}</TooltipContent>
      </Tooltip>
      {/* Beside the list, over the reading pane, so the list it filters stays in view. */}
      <PopoverContent side="inline-end" align="start" sideOffset={8} aria-label={t('list.filters.title')} className="w-72 p-3">
        {form}
      </PopoverContent>
    </Popover>
  )
}

interface FilterFormProps {
  filters: SearchFilters | undefined
  onChange: (next: SearchFilters | undefined) => void
  drafts: { from: string; to: string }
  setDrafts: (next: { from: string; to: string }) => void
  onCommitText: () => void
}

function FilterForm({ filters, onChange, drafts, setDrafts, onCommitText }: FilterFormProps) {
  const pending = {
    from: (filterText(drafts.from) ?? '') !== (filters?.from ?? ''),
    to: (filterText(drafts.to) ?? '') !== (filters?.to ?? ''),
  }
  const t = useT()
  const id = useId()
  const choice = dateChoiceOf(filters)
  // Custom is kept here once picked: with no day yet it holds no filter, and from a preset it
  // starts from the preset's own days, which would otherwise read back as that preset.
  const [customPicked, setCustomPicked] = useState(false)
  const shownChoice: DateChoice = customPicked ? 'custom' : choice

  function patch(next: Partial<SearchFilters>) {
    onChange(patchFilters(filters, next))
  }
  function pickDate(next: DateChoice) {
    setCustomPicked(next === 'custom')
    if (next === 'any') patch({ since: '', until: '' })
    else if (next !== 'custom') patch(presetRange(next))
  }
  function setDay(end: 'since' | 'until', value: string) {
    const since = end === 'since' ? value : (filters?.since ?? '')
    const until = end === 'until' ? value : (filters?.until ?? '')
    // A start after the end moves the other end with it, so the range always holds the day picked.
    if (since !== '' && until !== '' && since > until) {
      patch(end === 'since' ? { since, until: since } : { since: until, until })
      return
    }
    patch({ since, until })
  }
  function onTextKey(event: KeyboardEvent<HTMLInputElement>) {
    if (event.key !== 'Enter' || event.nativeEvent.isComposing) return
    event.preventDefault()
    onCommitText()
  }

  const toggles = [
    { key: 'unread', label: t('list.filters.unread') },
    { key: 'flagged', label: t('list.filters.flagged') },
    { key: 'attachments', label: t('list.filters.attachments') },
  ] as const
  const dateChoices: { value: DateChoice; label: string }[] = [
    { value: 'any', label: t('list.filters.anyTime') },
    { value: 'today', label: t('list.filters.today') },
    { value: 'last7', label: t('list.filters.last7') },
    { value: 'last30', label: t('list.filters.last30') },
    { value: 'custom', label: t('list.filters.custom') },
  ]
  const sizeLabel = (mb: number) => (mb === 0 ? t('list.filters.anySize') : t('list.filters.larger', { size: mb }))

  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-col gap-2.5">
        {toggles.map((toggle) => (
          <div key={toggle.key} className="flex items-center justify-between gap-3">
            <Label htmlFor={`${id}-${toggle.key}`} className="font-normal">
              {toggle.label}
            </Label>
            <Switch
              id={`${id}-${toggle.key}`}
              checked={filters?.[toggle.key] === true}
              onCheckedChange={(checked) => patch({ [toggle.key]: checked })}
            />
          </div>
        ))}
      </div>

      <div className="flex flex-col gap-3">
        {(['from', 'to'] as const).map((field) => (
          <div key={field} className="flex flex-col gap-1.5">
            <Label htmlFor={`${id}-${field}`}>{t(field === 'from' ? 'list.filters.from' : 'list.filters.to')}</Label>
            <div className="relative">
              <Input
                id={`${id}-${field}`}
                type="text"
                autoComplete="off"
                maxLength={MAX_FILTER_TEXT}
                value={drafts[field]}
                onChange={(event) => setDrafts({ ...drafts, [field]: event.target.value })}
                onKeyDown={onTextKey}
                className={pending[field] ? 'pe-8 pointer-coarse:pe-12' : undefined}
              />
              {/* Typed text applies on Enter or on closing; until then this says so, and applies it. */}
              {pending[field] && (
                <Button
                  type="button"
                  variant="ghost"
                  size="icon-xs"
                  aria-label={t('list.filters.apply')}
                  className="absolute top-1/2 end-1 -translate-y-1/2 text-muted-foreground hover:text-foreground pointer-coarse:end-0"
                  onClick={onCommitText}
                >
                  <CornerDownLeftIcon className="rtl:-scale-x-100" />
                </Button>
              )}
            </div>
          </div>
        ))}
      </div>

      <div className="flex flex-col gap-1.5">
        <span id={`${id}-date`} className="text-sm font-medium leading-none">
          {t('list.filters.date')}
        </span>
        <div role="group" aria-labelledby={`${id}-date`} className="flex flex-wrap gap-1">
          {dateChoices.map((option) => (
            <Toggle
              key={option.value}
              pressed={shownChoice === option.value}
              // Pressing the chosen one again keeps it: one of them is always the choice.
              onPressedChange={(pressed) => {
                if (pressed) pickDate(option.value)
              }}
              className="h-7 w-auto border-border px-2.5 text-xs text-foreground data-[pressed]:border-primary data-[pressed]:bg-primary data-[pressed]:text-primary-foreground data-[pressed]:hover:bg-primary/90 pointer-coarse:h-11 pointer-coarse:w-auto"
            >
              {option.label}
            </Toggle>
          ))}
        </div>
        {shownChoice === 'custom' && (
          <div className="mt-1 grid grid-cols-2 gap-2">
            <div className="flex min-w-0 flex-col gap-1">
              <Label htmlFor={`${id}-since`} className="text-xs font-normal text-muted-foreground">
                {t('list.filters.start')}
              </Label>
              <Input
                id={`${id}-since`}
                type="date"
                value={filters?.since ?? ''}
                max={filters?.until}
                onChange={(event) => setDay('since', event.target.value)}
              />
            </div>
            <div className="flex min-w-0 flex-col gap-1">
              <Label htmlFor={`${id}-until`} className="text-xs font-normal text-muted-foreground">
                {t('list.filters.end')}
              </Label>
              <Input
                id={`${id}-until`}
                type="date"
                value={filters?.until ?? ''}
                min={filters?.since}
                onChange={(event) => setDay('until', event.target.value)}
              />
            </div>
          </div>
        )}
      </div>

      <div className="flex flex-col gap-1.5">
        <Label htmlFor={`${id}-size`}>{t('list.filters.size')}</Label>
        <Select
          value={String(filters?.largerMb ?? 0)}
          onValueChange={(value) => {
            if (value !== null) patch({ largerMb: Number(value) })
          }}
          items={SIZES.map((mb) => ({ value: String(mb), label: sizeLabel(mb) }))}
        >
          <SelectTrigger id={`${id}-size`} className="w-full">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            {SIZES.map((mb) => (
              <SelectItem key={mb} value={String(mb)}>
                {sizeLabel(mb)}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      </div>
    </div>
  )
}
