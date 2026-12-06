/**
 * One step at a time, as setup, the external accounts' setup and Import mail show it: the row of steps
 * (each done, skipped, current or ahead), the step's heading with "Optional" beside it where it can be
 * skipped, what the step asks, and Back, Skip and the way on at the bottom. Every step reached so far
 * opens again from the row, also after going back. On a phone the row folds into segments and "Step 3
 * of 8". Focus moves to the heading (or the step's `focusOnOpen`) whenever the step changes, so a screen
 * reader starts at the new step.
 *
 * With `actions`, the step is a form: Enter in a field presses the step's submit button, so the way on
 * should be `type="submit"`; disabled, Enter does nothing. `WizardDialog` holds one in a dialog of a
 * fixed size, the step scrolling inside and the actions in a band along the bottom.
 */
import { createContext, useContext, useEffect, useId, useRef, useState, type FormEvent, type ReactNode } from 'react'
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@eigenpost/ui/components/alert-dialog'
import { Button } from '@eigenpost/ui/components/button'
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@eigenpost/ui/components/dialog'
import { cn } from '@eigenpost/ui/lib/utils'
import { StepBar, StepRail, type IndicatorStep, type StepState } from '@/step-indicator'
import { useT } from '@/i18n'

export interface WizardStep {
  id: string
  label: string
  /** Not needed: marked Optional, and the step offers Skip. */
  optional?: boolean
  /** The id of the element to focus when the step opens, instead of its heading: its first field, say. */
  focusOnOpen?: string
}

/** How each passed step ended, by id; a step without a mark and before the current one counts as done. */
export type WizardMarks = Readonly<Record<string, 'done' | 'skipped'>>

function stateOf(index: number, current: number, step: WizardStep, marks: WizardMarks): StepState {
  if (index === current) return 'current'
  const mark = marks[step.id]
  if (mark !== undefined) return mark
  return index < current ? 'done' : 'ahead'
}

/** Set by `WizardDialog`: the wizard inside lays itself out to fill it, the actions in its bottom band. */
const InDialog = createContext(false)

export function Wizard({
  label,
  steps,
  current,
  marks = {},
  onSelect,
  onSubmit,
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
  /** Opens a step already reached; without it the row only shows where things stand. */
  onSelect?: (index: number) => void
  /**
   * The step's form was sent: Enter in a field, or a `type="submit"` button. The page's own navigation
   * is already prevented. Only with `actions`, which make the step a form.
   */
  onSubmit?: (event: FormEvent<HTMLFormElement>) => void
  /** `rail` lists the titles beside the step where there is room; `bar` is always the segments. */
  layout?: 'rail' | 'bar'
  headingLevel?: 'h1' | 'h2' | 'h3'
  /** The heading, when it isn't the step's title. */
  title?: string
  actions?: ReactNode
  children: ReactNode
}) {
  const t = useT()
  const inDialog = useContext(InDialog)
  const captionId = useId()
  const heading = useRef<HTMLHeadingElement>(null)
  const step = steps[current]
  const focusOnOpen = step?.focusOnOpen

  // The furthest step reached stays a click away after going back.
  const [furthest, setFurthest] = useState(current)
  if (current > furthest) setFurthest(current)
  const reached = Math.max(furthest, current)

  const shown = useRef(current)
  useEffect(() => {
    // Not on the first showing: focus stays where the page (or the dialog) put it.
    if (shown.current === current) return
    shown.current = current
    const target = focusOnOpen === undefined ? null : document.getElementById(focusOnOpen)
    // A choice group isn't focusable itself; its selected option (the one in the tab order) is.
    const focusable = target?.getAttribute('role') === 'radiogroup' ? target.querySelector<HTMLElement>('[tabindex="0"]') : target
    ;(focusable ?? heading.current)?.focus()
  }, [current, focusOnOpen])

  const indicator: IndicatorStep[] = steps.map((item, index) => ({
    label: item.label,
    optional: item.optional,
    state: stateOf(index, current, item, marks),
    reachable: onSelect !== undefined && index !== current && (index <= reached || marks[item.id] !== undefined),
  }))
  const inRange = current >= 0 && current < steps.length
  const caption = inRange ? t('admin.setup.stepOf', { step: current + 1, count: steps.length }) : undefined
  const Heading = headingLevel

  const head = (
    <div className="flex flex-wrap items-baseline gap-x-2 gap-y-1">
      <Heading
        ref={heading}
        tabIndex={-1}
        data-wizard-heading
        aria-describedby={caption === undefined ? undefined : captionId}
        className={cn('font-semibold tracking-tight text-balance outline-none', headingLevel === 'h3' ? 'text-base' : 'text-lg')}
      >
        {title ?? step?.label}
      </Heading>
      {step?.optional && <span className="text-xs text-muted-foreground">{t('admin.steps.optional')}</span>}
      {caption !== undefined && (
        <span id={captionId} className="sr-only">
          {caption}
        </span>
      )}
    </div>
  )

  const select = onSelect === undefined ? undefined : (index: number) => onSelect(index)
  const bar = (className?: string) => <StepBar label={label} steps={indicator} caption={caption} onSelect={select} className={className} />
  const rail = (className?: string) => <StepRail label={label} steps={indicator} onSelect={(index) => onSelect?.(index)} className={className} />

  if (inDialog && actions !== undefined) {
    // Only one of the bar and the rail is displayed at a width, and `hidden` takes the other out of the
    // accessibility tree too.
    return (
      <WizardForm onSubmit={onSubmit} className="flex min-h-0 flex-1 flex-col" data-wizard data-wizard-focus={focusOnOpen}>
        <div className="flex min-h-0 flex-1 flex-col sm:flex-row">
          {layout === 'rail' && rail('w-56 shrink-0 overflow-y-auto py-6 ps-4 pe-2 max-sm:hidden')}
          {bar(cn('shrink-0 px-4 pt-4', layout === 'rail' && 'sm:hidden'))}
          <div className="flex min-h-0 min-w-0 flex-1 flex-col gap-4 overflow-y-auto p-4 sm:p-6">
            {head}
            {children}
          </div>
        </div>
        <div className="shrink-0 border-t bg-muted/50 px-4 py-3 sm:px-6">{actions}</div>
      </WizardForm>
    )
  }

  const body = (
    <div className="flex min-w-0 flex-col gap-4">
      {head}
      {children}
      {actions}
    </div>
  )
  const content =
    layout === 'bar' ? (
      <div className="flex flex-col gap-4">
        {bar()}
        {body}
      </div>
    ) : (
      <div className="grid gap-6 sm:grid-cols-[13rem_minmax(0,1fr)]">
        {bar('sm:hidden')}
        {rail('max-sm:hidden')}
        {body}
      </div>
    )
  return actions === undefined ? (
    <div data-wizard data-wizard-focus={focusOnOpen}>
      {content}
    </div>
  ) : (
    <WizardForm onSubmit={onSubmit} data-wizard data-wizard-focus={focusOnOpen}>
      {content}
    </WizardForm>
  )
}

function WizardForm({
  onSubmit,
  children,
  ...rest
}: {
  onSubmit?: (event: FormEvent<HTMLFormElement>) => void
  className?: string
  children: ReactNode
  'data-wizard': boolean
  'data-wizard-focus'?: string
}) {
  return (
    <form
      noValidate
      {...rest}
      onSubmit={(event) => {
        event.preventDefault()
        // Enter in a field with no submit button to press sends the form on its own; that is not a
        // press of the way on, so it goes no further.
        const submitter = (event.nativeEvent as SubmitEvent).submitter
        if (submitter === null) {
          event.stopPropagation()
          return
        }
        onSubmit?.(event)
      }}
    >
      {children}
    </form>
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
  /** The way on; `type="submit"` so Enter in a field presses it. */
  children?: ReactNode
}) {
  const t = useT()
  const inDialog = useContext(InDialog)
  return (
    <div className={cn('flex flex-wrap-reverse items-center justify-between gap-2', !inDialog && 'mt-2')}>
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

/** The element a dialog's wizard asks to open on: its step's `focusOnOpen`, else the heading. */
function wizardOpeningFocus(): HTMLElement | null {
  const root = document.querySelector<HTMLElement>('[data-slot=dialog-content] [data-wizard]')
  const id = root?.dataset.wizardFocus
  const named = id === undefined ? null : document.getElementById(id)
  return named ?? document.querySelector<HTMLElement>('[data-slot=dialog-content] [data-wizard-heading]')
}

/**
 * A wizard in a dialog: a fixed size near the top on a desktop so it doesn't jump between steps, the
 * whole screen on a phone, the step scrolling inside and the actions always in view at the bottom. Esc,
 * the close button or a click outside close it; with something typed or a step passed (`dirty`), it asks
 * first, in a confirmation that holds focus and opens on Keep editing. It opens with focus on the step's
 * heading and gives focus back to what opened it. `size="form"` is the same dialog for a short form: as
 * tall as its fields on a desktop, opening on the first control, with `footer` (Cancel, Save) kept in view.
 */
export function WizardDialog({
  open,
  title,
  dirty,
  discardTitle,
  size = 'wizard',
  footer,
  onClose,
  children,
}: {
  open: boolean
  title: string
  /** Closing would lose something: asked first. */
  dirty: boolean
  /** The question asked before losing it: "Discard this setup?". */
  discardTitle: string
  size?: 'wizard' | 'form'
  footer?: ReactNode
  onClose: () => void
  children: ReactNode
}) {
  const t = useT()
  const [asking, setAsking] = useState(false)
  const keepEditing = useRef<HTMLButtonElement>(null)

  function requestClose() {
    if (dirty) setAsking(true)
    else onClose()
  }

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!next) requestClose()
      }}
    >
      <DialogContent
        initialFocus={size === 'wizard' ? wizardOpeningFocus : undefined}
        className={cn(
          'flex flex-col gap-0 overflow-hidden p-0 sm:top-[4dvh] sm:translate-y-0 max-sm:inset-0 max-sm:h-dvh max-sm:max-h-dvh max-sm:max-w-none max-sm:translate-x-0 max-sm:translate-y-0 max-sm:rounded-none',
          size === 'wizard' ? 'sm:h-[min(92dvh,40rem)] sm:max-w-4xl' : 'sm:max-h-[92dvh] sm:max-w-lg',
        )}
      >
        <DialogHeader className="shrink-0 border-b px-4 py-3 pe-12">
          <DialogTitle className="text-lg font-semibold tracking-tight">{title}</DialogTitle>
        </DialogHeader>
        {/* A page may still hold the wizard in a form of its own: that form fills the space too. */}
        <div className="flex min-h-0 flex-1 flex-col [&>form]:flex [&>form]:min-h-0 [&>form]:flex-1 [&>form]:flex-col">
          <InDialog.Provider value={true}>{children}</InDialog.Provider>
        </div>
        {footer !== undefined && <div className="flex shrink-0 flex-wrap items-center justify-end gap-2 border-t bg-muted/50 px-4 py-3">{footer}</div>}
        {/* Inside the dialog, so it is the dialog's child: it holds focus while open, not the page behind. */}
        <AlertDialog open={asking} onOpenChange={setAsking}>
          <AlertDialogContent initialFocus={keepEditing}>
            <AlertDialogHeader>
              <AlertDialogTitle>{discardTitle}</AlertDialogTitle>
            </AlertDialogHeader>
            <AlertDialogFooter>
              <AlertDialogCancel ref={keepEditing}>{t('admin.wizard.keepEditing')}</AlertDialogCancel>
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
      </DialogContent>
    </Dialog>
  )
}
