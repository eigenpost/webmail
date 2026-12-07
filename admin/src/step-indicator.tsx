/**
 * Where someone is in a run of steps, as setup and the dashboard's wizards show it. The bar is a row of
 * segments with a line under it ("Step 2 of 6"): setup's look, and a phone's. The rail lists every step
 * by its title, numbered. Both are lists with `aria-current="step"` on the current one, and any step
 * already reached (done, skipped, or passed and come back from) opens on a click.
 *
 * The four states differ by more than the mark: current is ringed, done is solid, skipped is dashed and
 * says so, ahead is muted.
 */
import { CheckIcon, MinusIcon } from 'lucide-react'
import { cn } from '@eigenpost/ui/lib/utils'
import { useT } from '@/i18n'

export type StepState = 'done' | 'skipped' | 'current' | 'ahead'

export interface IndicatorStep {
  label: string
  state: StepState
  optional?: boolean
  /** Opens on a click: a step reached before, whatever its state, apart from the current one. */
  reachable?: boolean
}

/** What a screen reader says for a step: "Server, done", "Contacts and filters, optional". */
function spoken(step: IndicatorStep, t: ReturnType<typeof useT>): string {
  if (step.state === 'done') return t('admin.setup.stepDone', { step: step.label })
  if (step.state === 'skipped') return t('admin.steps.skipped', { step: step.label })
  if (step.optional) return t('admin.steps.optionalStep', { step: step.label })
  return step.label
}

function isReachable(step: IndicatorStep): boolean {
  return step.state !== 'current' && (step.reachable ?? (step.state === 'done' || step.state === 'skipped'))
}

// Current is the tallest and solid; done solid but lighter; skipped a dashed line; ahead a faint track.
const SEGMENT: Record<StepState, string> = {
  current: 'h-1.5 bg-primary',
  done: 'h-1 bg-primary/60',
  skipped: 'h-1 bg-[repeating-linear-gradient(to_right,var(--primary)_0_5px,transparent_5px_9px)] opacity-60',
  ahead: 'h-1 bg-foreground/12',
}

/**
 * Segments in a row, and `caption` under them when given. With `onSelect`, a reached segment is a
 * button whose hit area is a full touch target tall while the bar itself stays thin.
 */
export function StepBar({
  label,
  steps,
  caption,
  onSelect,
  className,
}: {
  label: string
  steps: readonly IndicatorStep[]
  caption?: string
  onSelect?: (index: number) => void
  className?: string
}) {
  const t = useT()
  return (
    <div className={cn('flex flex-col gap-2', className)}>
      {/* The rows are touch-target tall; the negative margin gives the height back so the bar sits as thin as it looks. */}
      <ol aria-label={label} className={cn('flex gap-1', onSelect !== undefined && '-my-4')}>
        {steps.map((step, index) => {
          const segment = (
            <span
              aria-hidden="true"
              className={cn('block w-full rounded-full transition-[height,background-color] duration-(--motion-fast) group-hover:opacity-75', SEGMENT[step.state])}
            />
          )
          return (
            <li key={index} aria-current={step.state === 'current' ? 'step' : undefined} className="flex flex-1">
              {onSelect !== undefined && isReachable(step) ? (
                <button
                  type="button"
                  className="group flex h-11 w-full items-center rounded-sm outline-none focus-visible:ring-2 focus-visible:ring-ring"
                  onClick={() => onSelect(index)}
                >
                  {segment}
                  <span className="sr-only">{spoken(step, t)}</span>
                </button>
              ) : (
                <span className={cn('flex w-full items-center', onSelect !== undefined && 'h-11')}>
                  {segment}
                  <span className="sr-only">{spoken(step, t)}</span>
                </span>
              )}
            </li>
          )
        })}
      </ol>
      {caption !== undefined && (
        <p aria-hidden="true" className="text-xs text-muted-foreground tabular-nums">
          {caption}
        </p>
      )}
    </div>
  )
}

const MARK: Record<StepState, string> = {
  done: 'bg-primary text-primary-foreground',
  current: 'bg-background text-foreground ring-2 ring-primary ring-offset-2 ring-offset-popover',
  skipped: 'border border-dashed border-foreground/40 text-muted-foreground',
  ahead: 'bg-muted text-muted-foreground',
}

/** Every step by its title; a reached step opens on a click. */
export function StepRail({
  label,
  steps,
  onSelect,
  className,
}: {
  label: string
  steps: readonly IndicatorStep[]
  onSelect: (index: number) => void
  className?: string
}) {
  const t = useT()
  return (
    <ol aria-label={label} className={cn('flex flex-col gap-0.5', className)}>
      {steps.map((step, index) => {
        const mark = (
          <span
            aria-hidden="true"
            className={cn('mt-px flex size-6 shrink-0 items-center justify-center rounded-full text-xs font-semibold tabular-nums', MARK[step.state])}
          >
            {step.state === 'done' ? <CheckIcon className="size-3.5" /> : step.state === 'skipped' ? <MinusIcon className="size-3.5" /> : index + 1}
          </span>
        )
        // One quiet word after the title at most: Skipped once skipped, Optional before then.
        const suffix = step.state === 'skipped' ? t('admin.steps.skippedWord') : step.optional ? t('admin.steps.optional') : null
        const text = (
          <span aria-hidden="true" className="flex min-w-0 flex-wrap items-baseline gap-x-1.5 pt-0.5 text-start">
            <span
              className={cn(
                'text-sm',
                step.state === 'current' && 'font-medium text-foreground',
                step.state === 'done' && 'text-foreground',
                (step.state === 'skipped' || step.state === 'ahead') && 'text-muted-foreground',
              )}
            >
              {step.label}
            </span>
            {suffix !== null && <span className="text-xs text-muted-foreground">{suffix}</span>}
          </span>
        )
        return (
          <li key={index} aria-current={step.state === 'current' ? 'step' : undefined}>
            {isReachable(step) ? (
              <button
                type="button"
                className="flex w-full items-start gap-2.5 rounded-md px-2 py-1.5 outline-none hover:bg-muted/60 focus-visible:ring-2 focus-visible:ring-ring pointer-coarse:min-h-11"
                onClick={() => onSelect(index)}
              >
                {mark}
                {text}
                <span className="sr-only">{spoken(step, t)}</span>
              </button>
            ) : (
              <span className={cn('flex items-start gap-2.5 rounded-md px-2 py-1.5', step.state === 'current' && 'bg-muted/60')}>
                {mark}
                {text}
                <span className="sr-only">{spoken(step, t)}</span>
              </span>
            )}
          </li>
        )
      })}
    </ol>
  )
}
