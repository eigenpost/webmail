/**
 * What every page of Settings is made of: a page (title, then groups), a group (heading, then rows
 * with a hairline between), and the one kind of row: its label on the left, its control on the
 * right, the control under the label where both don't fit.
 *
 * On or off is a switch; two or three short choices are segments; more, or longer, a menu.
 */
import { useId, type ReactNode } from 'react'
import { Link } from 'react-router'
import { ChevronRightIcon } from 'lucide-react'
import { Label } from '@eigenpost/ui/components/label'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@eigenpost/ui/components/select'
import { Switch } from '@eigenpost/ui/components/switch'
import { UnavailableIf } from '@eigenpost/ui/components/unavailable'
import { cn } from '@eigenpost/ui/lib/utils'
import { Segments } from '@/components/preference-choice-group'
import { usePreferences } from '@/context/preferences-context'
import { useT } from '@/i18n'
import type { Choice } from '@/lib/preference-choices'
import { preferenceOf, type PreferenceField } from '@/lib/preferences'
import { useFound } from '@/hooks/use-found'
import { SETTINGS, type SettingId } from '@/lib/settings-index'

export function SettingsPage({
  title,
  badge,
  description,
  actions,
  children,
}: {
  title: ReactNode
  /** A state that belongs to the title itself, shown right after it. */
  badge?: ReactNode
  description?: ReactNode
  /** Beside the title. */
  actions?: ReactNode
  children: ReactNode
}) {
  // One width on every page, beside the list it was opened from: the eye goes straight from the item
  // to its page, and moving between pages never shifts either edge.
  return (
    <div className="flex w-full max-w-2xl xl:max-w-[57.5rem] flex-col gap-8">
      <header className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2">
        <div className="flex min-w-0 flex-col gap-1">
          <div className="flex flex-wrap items-center gap-x-2.5 gap-y-1">
            <h2 className="min-w-0 text-xl font-semibold wrap-anywhere">{title}</h2>
            {badge}
          </div>
          {description !== undefined && <p className="text-sm text-muted-foreground">{description}</p>}
        </div>
        {actions}
      </header>
      {children}
    </div>
  )
}

/** The surface rows sit on. */
export const ROWS = 'flex flex-col divide-y rounded-xl bg-card text-card-foreground ring-1 ring-foreground/10'

/** A list with nothing in it yet: what would be there, and the way to add the first one, in place of
 *  the add button above the list. */
export function EmptyState({ text, action }: { text: string; action?: ReactNode }) {
  return (
    <div className="flex flex-col items-center gap-3 px-4 py-10 text-center text-sm text-muted-foreground">
      <p>{text}</p>
      {action}
    </div>
  )
}

export function SettingsGroup({
  anchor,
  title,
  description,
  actions,
  children,
}: {
  /** What the address's `#` calls the whole group, for a setting that is a list. */
  anchor?: string
  title?: string
  /** Under the heading, for a group that is a list and needs a word on where its items come from. */
  description?: ReactNode
  /** Beside the heading. */
  actions?: ReactNode
  children: ReactNode
}) {
  const id = useId()
  const found = useFound(anchor)
  return (
    <section aria-labelledby={title === undefined ? undefined : id} className="flex flex-col gap-2.5">
      {title !== undefined && (
        <div className="flex min-h-7 flex-wrap items-center justify-between gap-2">
          <div className="flex min-w-0 flex-col gap-0.5">
            <h3 id={id} className="min-w-0 text-sm font-semibold wrap-anywhere">
              {title}
            </h3>
            {description !== undefined && <p className="text-xs text-muted-foreground">{description}</p>}
          </div>
          {actions}
        </div>
      )}
      <div {...found} className={cn(ROWS, 'outline-none transition-colors duration-(--motion-slow) data-found:bg-selection')}>
        {children}
      </div>
    </section>
  )
}

/** A row's own look, for the few that aren't a label and a control. */
export const ROW =
  'px-4 py-3 outline-none transition-colors duration-(--motion-slow) first:rounded-t-xl last:rounded-b-xl data-found:bg-selection'

export interface SettingRowProps {
  /** What the address's `#` calls it. */
  anchor?: string
  label: ReactNode
  labelId?: string
  /** The control the label names; clicking the label uses it. */
  htmlFor?: string
  description?: ReactNode
  descriptionId?: string
  /** The control may go under the label where both don't fit. */
  wrap?: boolean
  children?: ReactNode
}

export function SettingRow({ anchor, label, labelId, htmlFor, description, descriptionId, wrap = true, children }: SettingRowProps) {
  const found = useFound(anchor)
  return (
    <div {...found} className={cn(ROW, 'flex min-h-14 items-center justify-between gap-x-6 gap-y-2.5', wrap && 'flex-wrap')}>
      <div className={cn('flex min-w-0 flex-col gap-0.5', wrap ? 'flex-[1_1_12rem]' : 'flex-1')}>
        {htmlFor === undefined ? (
          <span id={labelId} className="text-sm font-medium wrap-anywhere">
            {label}
          </span>
        ) : (
          <Label id={labelId} htmlFor={htmlFor} className="leading-normal">
            {label}
          </Label>
        )}
        {description && (
          <div id={descriptionId} className="text-xs text-pretty wrap-anywhere text-muted-foreground">
            {description}
          </div>
        )}
      </div>
      {children !== undefined && <div className="flex max-w-full shrink-0 flex-wrap items-center gap-2">{children}</div>}
    </div>
  )
}

export interface SwitchRowProps {
  anchor?: string
  label: ReactNode
  description?: ReactNode
  checked: boolean
  onChange: (on: boolean) => void
  disabled?: boolean
  /** Why it can't be changed here; shown in the description's place. */
  reason?: string
}

export function SwitchRow({ anchor, label, description, checked, onChange, disabled = false, reason }: SwitchRowProps) {
  const id = useId()
  const detail = reason ?? description
  return (
    <SettingRow
      anchor={anchor}
      label={label}
      htmlFor={id}
      description={detail}
      descriptionId={`${id}-description`}
      wrap={false}
    >
      <UnavailableIf reason={reason}>
        <Switch
          id={id}
          checked={checked}
          disabled={disabled}
          aria-describedby={detail ? `${id}-description` : undefined}
          onCheckedChange={(on) => {
            if (reason === undefined) onChange(on)
          }}
        />
      </UnavailableIf>
    </SettingRow>
  )
}

/** The widest row of segments a phone shows beside nothing else, in rem. */
const SEGMENTS_REM = 18
/** Where the scripts whose characters are twice as wide begin. */
const WIDE_FROM = 0x2e80

function textRem(text: string): number {
  let width = 0
  for (const char of text) width += (char.codePointAt(0) ?? 0) >= WIDE_FROM ? 1 : 0.5
  return width
}

/** Whether the choices fit as segments: at most three, and short in the language in use. */
function fitsSegments(labels: readonly string[], extraEm: number): boolean {
  if (labels.length > 3) return false
  return labels.reduce((sum, label) => sum + textRem(label) + 1.375 + extraEm, 0.5) <= SEGMENTS_REM
}

export interface ChoiceRowProps<V extends string | number | boolean> {
  anchor?: string
  label: string
  description?: ReactNode
  choices: ReadonlyArray<{ value: V; label: string }>
  /** `null`: none chosen yet. */
  value: V | null
  onChange: (value: V) => void
  disabled?: boolean
  /** Why it can't be changed here; shown in the description's place, and the choices are disabled. */
  reason?: string
  /** Always a menu: the choices are names someone gave. */
  menu?: boolean
  renderChoice?: (choice: { value: V; label: string }) => ReactNode
  /** Roughly how much wider `renderChoice` makes a choice than its label. */
  choiceExtraEm?: number
}

export function ChoiceRow<V extends string | number | boolean>({
  anchor,
  label,
  description: describedAs,
  choices,
  value,
  onChange,
  disabled: disabledByCaller = false,
  reason,
  menu = false,
  renderChoice,
  choiceExtraEm = 0,
}: ChoiceRowProps<V>) {
  const id = useId()
  const disabled = disabledByCaller || reason !== undefined
  const description = reason ?? describedAs
  const labelId = `${id}-label`
  const descriptionId = description ? `${id}-description` : undefined
  const segments =
    !menu &&
    fitsSegments(
    choices.map((choice) => choice.label),
    choiceExtraEm,
  )
  const shown = (choice: { value: V; label: string } | undefined) =>
    choice && (renderChoice ? renderChoice(choice) : choice.label)

  return (
    <SettingRow anchor={anchor} label={label} labelId={labelId} description={description} descriptionId={descriptionId}>
      {segments ? (
        <Segments
          labelId={labelId}
          descriptionId={descriptionId}
          choices={choices}
          value={value}
          onChange={onChange}
          disabled={disabled}
          renderChoice={renderChoice}
        />
      ) : (
        <Select
          value={value}
          disabled={disabled}
          onValueChange={(next) => {
            if (next !== null) onChange(next)
          }}
        >
          <SelectTrigger aria-labelledby={labelId} aria-describedby={descriptionId} className="max-w-full min-w-40">
            <SelectValue>{(current: V) => shown(choices.find((choice) => choice.value === current))}</SelectValue>
          </SelectTrigger>
          <SelectContent align="end">
            {choices.map((choice) => (
              <SelectItem key={String(choice.value)} value={choice.value}>
                {shown(choice)}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      )}
    </SettingRow>
  )
}

/** A setting of Settings' own, named as "Find a setting" names it, kept in the preferences. */
export function PreferenceChoiceRow<K extends PreferenceField>({
  setting,
  field,
  ...row
}: {
  setting: SettingId
  field: K
  description?: string
  choices: ReadonlyArray<Choice<K>>
  renderChoice?: (choice: { value: Choice<K>['value']; label: string }) => ReactNode
  choiceExtraEm?: number
}) {
  const t = useT()
  const { preferences, setPreference } = usePreferences()
  return (
    <ChoiceRow
      {...row}
      anchor={setting}
      label={t(SETTINGS[setting].label)}
      value={preferenceOf(preferences, field)}
      onChange={(value) => setPreference(field, value)}
    />
  )
}

/** As `PreferenceChoiceRow`, for one that is on or off. */
export function PreferenceSwitchRow<K extends BooleanField>({
  setting,
  field,
  description,
}: {
  setting: SettingId
  field: K
  description?: string
}) {
  const t = useT()
  const { preferences, setPreference } = usePreferences()
  return (
    <SwitchRow
      anchor={setting}
      label={t(SETTINGS[setting].label)}
      description={description}
      checked={preferenceOf(preferences, field) === true}
      onChange={(on) => setPreference(field, on)}
    />
  )
}

/** The preferences that are on or off. */
type BooleanField = {
  [K in PreferenceField]: [Choice<K>['value']] extends [boolean] ? K : never
}[PreferenceField]

/** A row that opens another page; `value` is the state there now, and `null` while it loads. */
export function LinkRow({
  anchor,
  to,
  label,
  value,
  problem = false,
}: {
  anchor?: string
  to: string
  label: string
  value: ReactNode
  problem?: boolean
}) {
  const found = useFound<HTMLAnchorElement>(anchor)
  return (
    <Link
      to={to}
      {...found}
      tabIndex={undefined}
      className="flex min-h-14 items-center gap-3 px-4 py-3 text-sm outline-none transition-colors duration-(--motion-slow) first:rounded-t-xl last:rounded-b-xl hover:bg-muted/50 focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset data-found:bg-selection"
    >
      <span className="flex min-w-0 flex-1 flex-wrap items-baseline justify-between gap-x-6 gap-y-0.5">
        <span className="font-medium">{label}</span>
        {/* A pause between the name and its state for screen readers, which would read "Filters3". */}
        <span className="sr-only">,</span>{' '}
        <span className={cn('min-w-0 wrap-anywhere', problem ? 'text-destructive' : 'text-muted-foreground')}>{value}</span>
      </span>
      <ChevronRightIcon aria-hidden="true" className="size-4 shrink-0 text-muted-foreground rtl:-scale-x-100" />
    </Link>
  )
}
