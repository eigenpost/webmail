/**
 * The reading pane's toolbar: navigation on the left (Back, Previous,
 * "N of M", Next), action groups on the right, More and Close at the end. Actions are
 * defined once and fold into More from the right end as the pane narrows (container
 * queries on the pane's own width, never the viewport's). Shared by the single message
 * (`message-view.tsx`) and the conversation (`conversation-view.tsx`, specs/022).
 */
import { Fragment, useRef, useState, type Ref } from 'react'
import { ArrowLeftIcon, ChevronLeftIcon, ChevronRightIcon, MoreVerticalIcon, XIcon } from 'lucide-react'
import { Button } from '@/components/ui/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuSub,
  DropdownMenuSubContent,
  DropdownMenuSubTrigger,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'
import { Unavailable, UnavailableMenuItem } from '@/components/unavailable'
import { useT } from '@/i18n'
import { cn } from '@/lib/utils'
import { FOLDS, type LabelRoom, type PaneAction } from './pane-action'

const LABELLED: Record<LabelRoom, { button: string; text: string }> = {
  reply: {
    button:
      'not-pointer-coarse:@min-[45rem]:w-auto not-pointer-coarse:@min-[45rem]:gap-1.5 not-pointer-coarse:@min-[45rem]:px-2.5 pointer-coarse:@min-[57rem]:w-auto pointer-coarse:@min-[57rem]:gap-1.5 pointer-coarse:@min-[57rem]:px-3',
    text: 'hidden not-pointer-coarse:@min-[45rem]:inline pointer-coarse:@min-[57rem]:inline',
  },
  actions: {
    button:
      'not-pointer-coarse:@min-[56rem]:w-auto not-pointer-coarse:@min-[56rem]:gap-1.5 not-pointer-coarse:@min-[56rem]:px-2.5 pointer-coarse:@min-[68rem]:w-auto pointer-coarse:@min-[68rem]:gap-1.5 pointer-coarse:@min-[68rem]:px-3',
    text: 'hidden not-pointer-coarse:@min-[56rem]:inline pointer-coarse:@min-[68rem]:inline',
  },
}

/** Icon-only header button + its tooltip, in one place — every one needs the same label
 * to double as both the tooltip text and the accessible name (there's no visible text
 * otherwise). */
export function ToolbarIconButton({
  label,
  onClick,
  disabled,
  className,
  buttonRef,
  labelled,
  unavailableReason,
  children,
}: {
  label: string
  onClick?: () => void
  disabled?: boolean
  className?: string
  buttonRef?: Ref<HTMLButtonElement>
  /** Shows `label` beside the icon when the header has this much room. */
  labelled?: LabelRoom
  /** Shown disabled with this reason in the tooltip's place; the label stays its name. */
  unavailableReason?: string
  children: React.ReactNode
}) {
  if (unavailableReason !== undefined) {
    return (
      <Unavailable reason={unavailableReason}>
        <Button
          ref={buttonRef}
          type="button"
          variant="ghost"
          size="icon-sm"
          aria-label={label}
          className={cn(labelled && LABELLED[labelled].button, className)}
        >
          {children}
          {labelled && <span className={LABELLED[labelled].text}>{label}</span>}
        </Button>
      </Unavailable>
    )
  }
  return (
    <Tooltip>
      <TooltipTrigger
        render={
          <Button
            ref={buttonRef}
            type="button"
            variant="ghost"
            size="icon-sm"
            onClick={onClick}
            disabled={disabled}
            aria-label={label}
            className={cn(labelled && LABELLED[labelled].button, className)}
          />
        }
      >
        {children}
        {labelled && <span className={LABELLED[labelled].text}>{label}</span>}
      </TooltipTrigger>
      <TooltipContent>{label}</TooltipContent>
    </Tooltip>
  )
}

/** The line between toolbar groups. */
const GROUP_DIVIDER = 'mx-1 h-4 w-px shrink-0 bg-border'

/** Previous/Next and the position fold into More below 28rem with a coarse pointer:
 * Back and four 44px actions fill a phone's header. */
const NAV_FOLDS = 'pointer-coarse:@max-[28rem]:hidden'

function isHidden(element: HTMLElement | null): boolean {
  return element !== null && window.getComputedStyle(element).display === 'none'
}

/** A folder menu's items. */
function DestinationItems({ action }: { action: Extract<PaneAction, { kind: 'folders' }> }) {
  return action.destinations.map((destination) => (
    <DropdownMenuItem key={destination.value} title={destination.value} onClick={() => action.onPick(destination.value)}>
      <span className="truncate">{destination.label}</span>
    </DropdownMenuItem>
  ))
}

/** An action as a More item (a folder menu as a submenu). */
export function ActionItem({ action }: { action: PaneAction }) {
  if (action.unavailableReason !== undefined) {
    return (
      <UnavailableMenuItem reason={action.unavailableReason} icon={action.icon}>
        {action.label}
      </UnavailableMenuItem>
    )
  }
  if (action.kind === 'folders') {
    return (
      <DropdownMenuSub>
        <DropdownMenuSubTrigger disabled={action.disabled}>
          {action.icon}
          {action.label}
        </DropdownMenuSubTrigger>
        <DropdownMenuSubContent className="max-w-72">
          <DestinationItems action={action} />
        </DropdownMenuSubContent>
      </DropdownMenuSub>
    )
  }
  return (
    <DropdownMenuItem
      variant={action.destructive ? 'destructive' : 'default'}
      onClick={action.onSelect}
      disabled={action.disabled}
    >
      {action.icon}
      {action.label}
    </DropdownMenuItem>
  )
}

export interface PaneToolbarProps {
  /** Back to the list (one pane at a time). */
  onBack?: () => void
  /** Back's name, when it goes somewhere other than the list. */
  backLabel?: string
  /** Previous, Next and the position; off where there is no list to step through. */
  showNavigation?: boolean
  onPrevious?: () => void
  onNext?: () => void
  hasPrevious?: boolean
  hasNext?: boolean
  positionLabel?: string
  /** Rows are ticked in the list: navigation stays unfolded. */
  listSelecting: boolean
  /** The toolbar's accessible name. */
  label: string
  /** The toolbar's action groups, left to right. */
  groups: PaneAction[][]
  /** More's groups; `null` shows no More. */
  menuGroups: PaneAction[][] | null
  /** The line before More, shown with this class (folding with an action). */
  moreDivider?: string
  onClose?: () => void
}

export function PaneToolbar({
  onBack,
  backLabel,
  showNavigation = true,
  onPrevious,
  onNext,
  hasPrevious,
  hasNext,
  positionLabel,
  listSelecting,
  label,
  groups,
  menuGroups,
  moreDivider,
  onClose,
}: PaneToolbarProps) {
  const t = useT()
  // The folding buttons, and which of them the container query hid when More last
  // opened: More lists those instead. The same for Previous/Next.
  const foldingRefs = useRef(new Map<string, HTMLElement>())
  const [folded, setFolded] = useState<ReadonlySet<string>>(new Set())
  const navProbeRef = useRef<HTMLDivElement>(null)
  const [navFolded, setNavFolded] = useState(false)

  const foldedActions = groups.flat().filter((action) => folded.has(action.id))

  /** Keeps a folding button's element, to tell when the container query hid it. */
  function foldingRef(action: PaneAction) {
    if (action.fold === undefined) return undefined
    return (element: HTMLElement | null) => {
      if (element) foldingRefs.current.set(action.id, element)
      else foldingRefs.current.delete(action.id)
    }
  }

  function actionButton(action: PaneAction) {
    // Red, as in menus, only for what can't be undone (Delete forever… in Trash).
    const className = cn(action.fold && FOLDS[action.fold], action.destructive && 'text-destructive hover:text-destructive')
    if (action.unavailableReason !== undefined) {
      // The reason takes the tooltip's place; the label stays the accessible name.
      return (
        <Unavailable key={action.id} reason={action.unavailableReason}>
          <Button
            ref={foldingRef(action)}
            type="button"
            variant="ghost"
            size="icon-sm"
            aria-label={action.label}
            className={cn(action.labelled && LABELLED[action.labelled].button, className)}
          >
            {action.icon}
            {action.labelled && <span className={LABELLED[action.labelled].text}>{action.label}</span>}
          </Button>
        </Unavailable>
      )
    }
    if (action.kind === 'command') {
      return (
        <ToolbarIconButton
          key={action.id}
          label={action.label}
          onClick={action.onSelect}
          disabled={action.disabled}
          className={className}
          buttonRef={foldingRef(action)}
          labelled={action.labelled}
        >
          {action.icon}
        </ToolbarIconButton>
      )
    }
    return (
      <DropdownMenu key={action.id}>
        <Tooltip>
          <TooltipTrigger
            render={
              <DropdownMenuTrigger
                render={
                  <Button
                    ref={foldingRef(action)}
                    type="button"
                    variant="ghost"
                    size="icon-sm"
                    aria-label={action.label}
                    disabled={action.disabled}
                    className={className}
                  />
                }
              />
            }
          >
            {action.icon}
          </TooltipTrigger>
          <TooltipContent>{action.label}</TooltipContent>
        </Tooltip>
        <DropdownMenuContent align="end" className="w-auto max-w-72">
          <DestinationItems action={action} />
        </DropdownMenuContent>
      </DropdownMenu>
    )
  }

  /** The line before a group, shown while the group's first button is. */
  function groupDivider(group: PaneAction[]) {
    const first = group[0]
    if (first === undefined) return null
    return <span aria-hidden="true" className={cn(GROUP_DIVIDER, first.fold && FOLDS[first.fold])} />
  }

  return (
    // Navigation on the left (Back, Previous, "N of M", Next), actions pushed right. The
    // marker lets a tiled message find its bar, whose empty space is its drag handle.
    <div data-pane-toolbar="" className="flex items-center gap-2">
      <div className="flex min-w-0 items-center gap-0.5">
        {onBack && (
          <ToolbarIconButton label={backLabel ?? t('shell.paneToolbar.back')} onClick={onBack}>
            <ArrowLeftIcon className="rtl:-scale-x-100" />
          </ToolbarIconButton>
        )}
        {showNavigation && (
          <div ref={navProbeRef} className={cn('flex shrink-0 items-center gap-0.5', !listSelecting && NAV_FOLDS)}>
            <ToolbarIconButton label={t('shell.paneToolbar.previous')} onClick={onPrevious} disabled={!hasPrevious}>
              <ChevronLeftIcon className="rtl:-scale-x-100" />
            </ToolbarIconButton>
            {positionLabel && (
              <span className="px-0.5 text-xs whitespace-nowrap text-muted-foreground tabular-nums">{positionLabel}</span>
            )}
            <ToolbarIconButton label={t('shell.paneToolbar.next')} onClick={onNext} disabled={!hasNext}>
              <ChevronRightIcon className="rtl:-scale-x-100" />
            </ToolbarIconButton>
          </div>
        )}
      </div>
      <div role="toolbar" aria-label={label} className="ms-auto flex shrink-0 items-center gap-0.5">
        {groups.map((group, index) => (
          <Fragment key={group[0]?.id ?? index}>
            {index > 0 && groupDivider(group)}
            {group.map(actionButton)}
          </Fragment>
        ))}
        {menuGroups !== null && moreDivider !== undefined && (
          <span aria-hidden="true" className={cn(GROUP_DIVIDER, moreDivider)} />
        )}
        {menuGroups !== null && (
          <DropdownMenu
            onOpenChange={(open) => {
              if (!open) return
              const hidden = new Set<string>()
              for (const [id, element] of foldingRefs.current) if (isHidden(element)) hidden.add(id)
              setFolded(hidden)
              setNavFolded(isHidden(navProbeRef.current))
            }}
          >
            <Tooltip>
              <TooltipTrigger
                render={
                  <DropdownMenuTrigger render={<Button type="button" variant="ghost" size="icon-sm" aria-label={t('shell.paneToolbar.more')} />} />
                }
              >
                <MoreVerticalIcon />
              </TooltipTrigger>
              <TooltipContent>{t('shell.paneToolbar.more')}</TooltipContent>
            </Tooltip>
            <DropdownMenuContent align="end" className="w-auto">
              {navFolded && (
                <>
                  <DropdownMenuItem onClick={onPrevious} disabled={!hasPrevious}>
                    <ChevronLeftIcon className="rtl:-scale-x-100" />
                    {t('shell.paneToolbar.previous')}
                  </DropdownMenuItem>
                  <DropdownMenuItem onClick={onNext} disabled={!hasNext}>
                    <ChevronRightIcon className="rtl:-scale-x-100" />
                    {t('shell.paneToolbar.next')}
                  </DropdownMenuItem>
                  <DropdownMenuSeparator />
                </>
              )}
              {foldedActions.length > 0 && (
                <>
                  {foldedActions.map((action) => (
                    <ActionItem key={action.id} action={action} />
                  ))}
                  <DropdownMenuSeparator />
                </>
              )}
              {menuGroups.map((group, index) => (
                <Fragment key={group[0]?.id ?? index}>
                  {index > 0 && <DropdownMenuSeparator />}
                  {group.map((action) => (
                    <ActionItem key={action.id} action={action} />
                  ))}
                </Fragment>
              ))}
            </DropdownMenuContent>
          </DropdownMenu>
        )}
        {onClose && (
          <>
            <span aria-hidden="true" className={GROUP_DIVIDER} />
            <ToolbarIconButton label={t('common.close')} onClick={onClose}>
              <XIcon />
            </ToolbarIconButton>
          </>
        )}
      </div>
    </div>
  )
}
