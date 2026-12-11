/**
 * One option as a segmented set of toggle buttons (`aria-pressed`) inside a labelled group.
 * `PreferenceChoiceGroup` binds it to a preference: every change goes
 * through `usePreferences()`, which applies it at once and saves it in the background.
 * Booleans use On · Off (`ON_OFF` in lib/preference-choices.ts). `ChoiceGroup` is the same
 * control unbound, for an option whose change needs more than a save (new-mail notifications ask
 * the browser first).
 *
 * `description` is the one muted line under the label;
 * `renderChoice` replaces a choice's label with its own content (examples), and
 * `choiceExtraEm` is roughly how much wider that content is than the label.
 *
 * A group that doesn't fit its container stacks its choices at full width (container query):
 * its width is estimated from the labels in em, so it follows the text size, and rounded up
 * to one of the fixed thresholds below. After a change the pressed button is scrolled back
 * into view: a new text size moves everything under the pointer.
 */
import { useId, type ReactNode } from 'react'
import { Button } from '@eigenpost/ui/components/button'
import { usePreferences } from '@/context/preferences-context'
import type { Choice } from '@/lib/preference-choices'
import { preferenceOf, type PreferenceField } from '@/lib/preferences'
import { cn } from '@eigenpost/ui/lib/utils'

/** Container widths (rem) below which a group stacks, each with its literal class so
 * Tailwind generates it. */
const STACK_BELOW: ReadonlyArray<readonly [number, string]> = [
  [16, '@max-[16rem]:flex-col @max-[16rem]:w-full'],
  [18, '@max-[18rem]:flex-col @max-[18rem]:w-full'],
  [20, '@max-[20rem]:flex-col @max-[20rem]:w-full'],
  [22, '@max-[22rem]:flex-col @max-[22rem]:w-full'],
  [24, '@max-[24rem]:flex-col @max-[24rem]:w-full'],
  [26, '@max-[26rem]:flex-col @max-[26rem]:w-full'],
  [28, '@max-[28rem]:flex-col @max-[28rem]:w-full'],
  [32, '@max-[32rem]:flex-col @max-[32rem]:w-full'],
  [36, '@max-[36rem]:flex-col @max-[36rem]:w-full'],
  [40, '@max-[40rem]:flex-col @max-[40rem]:w-full'],
]

/** Average width of a 14 px sentence-case character, and a button's padding, in rem. */
const CHAR_REM = 0.5
const BUTTON_PADDING_REM = 1.5

function stackClass(labels: readonly string[], extraEm: number): string {
  const width =
    labels.reduce((sum, label) => sum + label.length * CHAR_REM + BUTTON_PADDING_REM + extraEm, 0) +
    labels.length * 0.125 +
    0.25
  return (STACK_BELOW.find(([rem]) => rem >= width) ?? STACK_BELOW[STACK_BELOW.length - 1])[1]
}

export interface ChoiceGroupProps<V> {
  label: string
  description?: string
  choices: ReadonlyArray<{ value: V; label: string }>
  value: V
  onChange: (value: V) => void
  disabled?: boolean
  renderChoice?: (choice: { value: V; label: string }) => ReactNode
  choiceExtraEm?: number
}

export function ChoiceGroup<V>({
  label,
  description,
  choices,
  value,
  onChange,
  disabled = false,
  renderChoice,
  choiceExtraEm = 0,
}: ChoiceGroupProps<V>) {
  const labelId = useId()
  const descriptionId = useId()

  return (
    <div className="@container flex flex-col gap-2">
      <div className="flex flex-col gap-0.5">
        <span id={labelId} className="text-sm font-medium">
          {label}
        </span>
        {description && (
          <p id={descriptionId} className="text-xs text-muted-foreground">
            {description}
          </p>
        )}
      </div>
      <Segments
        labelId={labelId}
        descriptionId={description ? descriptionId : undefined}
        choices={choices}
        value={value}
        onChange={onChange}
        disabled={disabled}
        renderChoice={renderChoice}
        className={stackClass(
          choices.map((choice) => choice.label),
          choiceExtraEm,
        )}
      />
    </div>
  )
}

/** The buttons alone, named by a label elsewhere. */
export function Segments<V>({
  labelId,
  descriptionId,
  choices,
  value,
  onChange,
  disabled = false,
  renderChoice,
  className,
}: {
  labelId: string
  descriptionId?: string
  choices: ReadonlyArray<{ value: V; label: string }>
  /** `null`: none chosen yet. */
  value: V | null
  onChange: (value: V) => void
  disabled?: boolean
  renderChoice?: (choice: { value: V; label: string }) => ReactNode
  className?: string
}) {
  return (
    <div
      role="group"
      aria-labelledby={labelId}
      aria-describedby={descriptionId}
      className={cn('inline-flex w-fit max-w-full gap-0.5 rounded-lg bg-muted p-0.5', className)}
    >
      {choices.map((choice) => {
        const pressed = value === choice.value
        return (
          <Button
            key={String(choice.value)}
            type="button"
            variant="ghost"
            aria-pressed={pressed}
            disabled={disabled}
            onClick={(event) => {
              const button = event.currentTarget
              onChange(choice.value)
              requestAnimationFrame(() => button.scrollIntoView({ block: 'nearest' }))
            }}
            className={cn(
              'px-3 text-muted-foreground hover:text-foreground',
              pressed && 'bg-background text-foreground shadow-sm hover:bg-background dark:bg-input/50 dark:hover:bg-input/50',
            )}
          >
            {renderChoice ? renderChoice(choice) : choice.label}
          </Button>
        )
      })}
    </div>
  )
}

export function PreferenceChoiceGroup<K extends PreferenceField>({
  field,
  label,
  description,
  choices,
  renderChoice,
  choiceExtraEm,
  disabled = false,
}: {
  field: K
  label: string
  description?: string
  choices: ReadonlyArray<Choice<K>>
  renderChoice?: (choice: Choice<K>) => ReactNode
  choiceExtraEm?: number
  disabled?: boolean
}) {
  const { preferences, setPreference } = usePreferences()

  return (
    <ChoiceGroup
      label={label}
      description={description}
      choices={choices}
      value={preferenceOf(preferences, field)}
      onChange={(value) => setPreference(field, value)}
      renderChoice={renderChoice}
      choiceExtraEm={choiceExtraEm}
      disabled={disabled}
    />
  )
}
