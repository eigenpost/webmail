/**
 * Where someone is in a run of steps, as setup and the sign-in providers' setup show it. The bar is a
 * row of segments with a line under it ("Step 2 of 6"): setup's look, and a phone's. The rail lists
 * every step by its title, numbered, the current one marked and the done or skipped ones a click away.
 * Both are lists with `aria-current="step"` on the current one.
 */
import { CheckIcon, MinusIcon } from 'lucide-react'
import { cn } from '@imapio/ui/lib/utils'
import { useT } from '@/i18n'

export type StepState = 'done' | 'skipped' | 'current' | 'ahead'

export interface IndicatorStep {
  label: string
  state: StepState
  optional?: boolean
}

function spoken(step: IndicatorStep, t: ReturnType<typeof useT>): string {
  if (step.state === 'done') return t('admin.setup.stepDone', { step: step.label })
  if (step.state === 'skipped') return t('admin.steps.skipped', { step: step.label })
  return step.label
}

const SEGMENT: Record<StepState, string> = {
  done: 'bg-primary',
  current: 'bg-primary/45',
  skipped: 'bg-primary/20',
  ahead: 'bg-foreground/12',
}

/** Segments in a row, and `caption` under them when given. */
export function StepBar({ label, steps, caption, className }: { label: string; steps: readonly IndicatorStep[]; caption?: string; className?: string }) {
  const t = useT()
  return (
    <div className={cn('flex flex-col gap-2', className)}>
      <ol aria-label={label} className="flex gap-1">
        {steps.map((step, index) => (
          <li
            key={index}
            aria-current={step.state === 'current' ? 'step' : undefined}
            className={cn('h-1 flex-1 rounded-full transition-colors duration-(--motion-fast)', SEGMENT[step.state])}
          >
            <span className="sr-only">{spoken(step, t)}</span>
          </li>
        ))}
      </ol>
      {caption !== undefined && (
        <p aria-hidden="true" className="text-xs text-muted-foreground tabular-nums">
          {caption}
        </p>
      )}
    </div>
  )
}

/** Every step by its title; a step already passed (done or skipped) opens on a click. */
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
        const reachable = step.state === 'done' || step.state === 'skipped'
        const mark = (
          <span
            aria-hidden="true"
            className={cn(
              'flex size-6 shrink-0 items-center justify-center rounded-full text-xs font-semibold tabular-nums',
              step.state === 'done' && 'bg-primary text-primary-foreground',
              step.state === 'current' && 'bg-foreground text-background',
              step.state === 'skipped' && 'border border-dashed border-foreground/30 text-muted-foreground',
              step.state === 'ahead' && 'bg-muted text-muted-foreground',
            )}
          >
            {step.state === 'done' ? <CheckIcon className="size-3.5" /> : step.state === 'skipped' ? <MinusIcon className="size-3.5" /> : index + 1}
          </span>
        )
        const text = (
          <span className="flex min-w-0 flex-col text-start">
            <span className={cn('text-sm', step.state === 'current' ? 'font-medium text-foreground' : 'text-muted-foreground')}>{step.label}</span>
            {(step.optional || step.state === 'skipped') && (
              <span className="text-xs text-muted-foreground">{step.state === 'skipped' ? t('admin.steps.skippedWord') : t('admin.steps.optional')}</span>
            )}
          </span>
        )
        return (
          <li key={index} aria-current={step.state === 'current' ? 'step' : undefined}>
            {reachable ? (
              <button
                type="button"
                aria-label={spoken(step, t)}
                className="flex w-full items-start gap-2.5 rounded-md px-2 py-1.5 outline-none hover:bg-muted/60 focus-visible:ring-2 focus-visible:ring-ring pointer-coarse:min-h-11"
                onClick={() => onSelect(index)}
              >
                {mark}
                {text}
              </button>
            ) : (
              <span className="flex items-start gap-2.5 px-2 py-1.5">
                {mark}
                {text}
              </span>
            )}
          </li>
        )
      })}
    </ol>
  )
}
