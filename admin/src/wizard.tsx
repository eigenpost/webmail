/**
 * One step at a time, as setup, the sign-in providers' setup and Import mail show it: the row of steps
 * (each done, skipped, current or ahead), the step's heading with "Optional" beside it where it can be
 * skipped, what the step asks, and Back, Skip and the way on at the bottom. A step already passed opens
 * again from the row. On a phone the row folds into segments and "Step 3 of 8". Focus moves to the
 * heading whenever the step changes, so a screen reader starts at the new step. `WizardDialog` holds one
 * in a dialog.
 */
import { useEffect, useRef, useState, type ReactNode } from 'react'
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@imapio/ui/components/alert-dialog'
import { Button } from '@imapio/ui/components/button'
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@imapio/ui/components/dialog'
import { cn } from '@imapio/ui/lib/utils'
import { StepBar, StepRail, type IndicatorStep, type StepState } from '@/step-indicator'
import { useT } from '@/i18n'

export interface WizardStep {
  id: string
  label: string
  /** Not needed: marked Optional, and the step offers Skip. */
  optional?: boolean
}

/** How each passed step ended, by id; a step without a mark and before the current one counts as done. */
export type WizardMarks = Readonly<Record<string, 'done' | 'skipped'>>

function stateOf(index: number, current: number, step: WizardStep, marks: WizardMarks): StepState {
  if (index === current) return 'current'
  const mark = marks[step.id]
  if (mark !== undefined) return mark
  return index < current ? 'done' : 'ahead'
}

export function Wizard({
  label,
  steps,
  current,
  marks = {},
  onSelect,
  layout = 'rail',
  headingLevel = 'h3',
  title,
  actions,
  children,
}: {
  /** The row's name for a screen reader. */
  label: string
  steps: readonly WizardStep[]
  /** The step showing; -1 before the first, `steps.length` after the last. */
  current: number
  marks?: WizardMarks
  /** Opens a step already passed; without it the row only shows where things stand. */
  onSelect?: (index: number) => void
  /** `rail` lists the titles beside the step where there is room; `bar` is always the segments. */
  layout?: 'rail' | 'bar'
  headingLevel?: 'h1' | 'h2' | 'h3'
  /** The heading, when it isn't the step's title. */
  title?: string
  actions?: ReactNode
  children: ReactNode
}) {
  const t = useT()
  const heading = useRef<HTMLHeadingElement>(null)
  const shown = useRef(current)
  useEffect(() => {
    // Not on the first showing: focus stays where the page put it.
    if (shown.current === current) return
    shown.current = current
    heading.current?.focus()
  }, [current])

  const step = steps[current]
  const indicator: IndicatorStep[] = steps.map((item, index) => ({
    label: item.label,
    optional: item.optional,
    state: stateOf(index, current, item, marks),
  }))
  const inRange = current >= 0 && current < steps.length
  const caption = inRange ? t('admin.setup.stepOf', { step: current + 1, count: steps.length }) : undefined
  const Heading = headingLevel

  const body = (
    <div className="flex min-w-0 flex-col gap-4">
      <div className="flex flex-wrap items-baseline gap-x-2 gap-y-1">
        <Heading
          ref={heading}
          tabIndex={-1}
          data-wizard-heading
          className={cn('font-semibold tracking-tight text-balance outline-none', headingLevel === 'h3' ? 'text-base' : 'text-lg')}
        >
          {title ?? step?.label}
        </Heading>
        {step?.optional && <span className="text-xs text-muted-foreground">{t('admin.steps.optional')}</span>}
      </div>
      {children}
      {actions}
    </div>
  )

  if (layout === 'bar') {
    return (
      <div className="flex flex-col gap-4">
        <StepBar label={label} steps={indicator} caption={caption} />
        {body}
      </div>
    )
  }
  return (
    <div className="grid gap-6 sm:grid-cols-[13rem_minmax(0,1fr)]">
      <StepBar label={label} steps={indicator} caption={caption} className="sm:hidden" />
      <StepRail label={label} steps={indicator} onSelect={(index) => onSelect?.(index)} className="max-sm:hidden" />
      {body}
    </div>
  )
}

/** The row under a step: Back at the start; Skip, where the step can be skipped, and the way on at the end. */
export function WizardActions({
  back,
  onBack,
  backDisabled,
  onSkip,
  skipDisabled,
  children,
}: {
  /** A Back of the step's own, instead of `onBack`. */
  back?: ReactNode
  onBack?: () => void
  backDisabled?: boolean
  onSkip?: () => void
  skipDisabled?: boolean
  children?: ReactNode
}) {
  const t = useT()
  return (
    <div className="mt-2 flex flex-wrap-reverse items-center justify-between gap-2">
      <div className="flex items-center gap-2">
        {back ??
          (onBack !== undefined && (
            <Button type="button" variant="ghost" disabled={backDisabled} onClick={onBack}>
              {t('admin.setup.back')}
            </Button>
          ))}
      </div>
      <div className="ms-auto flex flex-wrap items-center gap-2">
        {onSkip !== undefined && (
          <Button type="button" variant="outline" disabled={skipDisabled} onClick={onSkip}>
            {t('admin.setup.skip')}
          </Button>
        )}
        {children}
      </div>
    </div>
  )
}

/**
 * A wizard in a dialog: large beside the page on a desktop, the whole screen on a phone, its content
 * scrolling inside. Esc, the close button or a click outside close it; with something typed or a step
 * passed (`dirty`), it asks first. It opens with focus on the step's heading and gives focus back to
 * what opened it.
 */
export function WizardDialog({
  open,
  title,
  dirty,
  discardTitle,
  onClose,
  children,
}: {
  open: boolean
  title: string
  /** Closing would lose something: asked first. */
  dirty: boolean
  /** The question asked before losing it: "Discard this setup?". */
  discardTitle: string
  onClose: () => void
  children: ReactNode
}) {
  const t = useT()
  const [asking, setAsking] = useState(false)

  function requestClose() {
    if (dirty) setAsking(true)
    else onClose()
  }

  return (
    <>
      <Dialog
        open={open}
        onOpenChange={(next) => {
          if (!next) requestClose()
        }}
      >
        <DialogContent
          initialFocus={() => document.querySelector<HTMLElement>('[data-slot=dialog-content] [data-wizard-heading]')}
          className="flex max-h-[min(92dvh,52rem)] flex-col gap-0 overflow-hidden p-0 sm:max-w-4xl max-sm:inset-0 max-sm:h-dvh max-sm:max-h-dvh max-sm:max-w-none max-sm:translate-x-0 max-sm:translate-y-0 max-sm:rounded-none"
        >
          <DialogHeader className="shrink-0 border-b px-4 py-3 pe-12">
            <DialogTitle className="text-lg font-semibold tracking-tight">{title}</DialogTitle>
          </DialogHeader>
          <div className="min-h-0 flex-1 overflow-y-auto p-4 sm:p-6">{children}</div>
        </DialogContent>
      </Dialog>
      <AlertDialog open={asking} onOpenChange={setAsking}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{discardTitle}</AlertDialogTitle>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t('admin.wizard.keepEditing')}</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              onClick={() => {
                setAsking(false)
                onClose()
              }}
            >
              {t('admin.wizard.discard')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  )
}
