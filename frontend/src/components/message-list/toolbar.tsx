/** The list header: folder name or selection count, the action toolbar, Empty trash
 * and the search box. */
import type React from 'react'
import type { ReactNode } from 'react'
import {
  ArchiveIcon,
  ArchiveRestoreIcon,
  FlagIcon,
  FlagOffIcon,
  FolderInputIcon,
  MailIcon,
  MailOpenIcon,
  MoreVerticalIcon,
  SearchIcon,
  Trash2Icon,
  Undo2Icon,
  XIcon,
} from 'lucide-react'
import type { Folder, MessageSummary, SearchScope, SpecialFolders } from '@/lib/api-types'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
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
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Switch } from '@/components/ui/switch'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'
import { cn } from '@/lib/utils'
import type { BulkActionKind, MoveKind, OpenMessage } from './types'

/** Icon-only toolbar button with a hover tooltip carrying its accessible name —
 * same `Tooltip`/`TooltipTrigger`(`render`)/`TooltipContent` composition
 * `message-view.tsx`'s own `ToolbarIconButton` uses, just with an event-carrying
 * `onClick` since these buttons need the click event for `handleMove`/
 * `handleToggleRead`/`handleToggleFlag`'s `stopPropagation`/`preventDefault`. */
function ToolbarIconButton({
  label,
  onClick,
  disabled,
  className,
  children,
}: {
  label: string
  onClick?: (event: React.MouseEvent<HTMLButtonElement>) => void
  disabled?: boolean
  className?: string
  children: React.ReactNode
}) {
  return (
    <Tooltip>
      <TooltipTrigger
        render={
          <Button
            type="button"
            variant="ghost"
            size="icon-sm"
            onClick={onClick}
            disabled={disabled}
            aria-label={label}
            className={className}
          />
        }
      >
        {children}
      </TooltipTrigger>
      <TooltipContent>{label}</TooltipContent>
    </Tooltip>
  )
}

export interface MessageListToolbarProps {
  specialFolders?: SpecialFolders | null
  allVisibleSelected: boolean
  someVisibleSelected: boolean
  onToggleSelectAllVisible: () => void
  bulkModeActive: boolean
  bulkPending: boolean
  openMessage: OpenMessage | null
  toolbarActiveCount: number
  /** False in Sent and Drafts, where read state means nothing. */
  showReadToggle: boolean
  toolbarIsUnread: boolean
  toolbarIsFlagged: boolean
  isViewingArchive: boolean
  isViewingTrash: boolean
  moveDestinations: Folder[]
  bulkMoveDest: string
  setBulkMoveDest: (value: string) => void
  handleBulkAction: (kind: BulkActionKind, destFolder?: string) => Promise<void>
  requestBulkAction: (kind: 'move' | 'delete', destFolder?: string) => void
  handleToggleRead: (
    message: MessageSummary,
    messageFolder: string,
    isSearchRow: boolean,
    event: React.SyntheticEvent,
  ) => Promise<void>
  handleToggleFlag: (
    message: MessageSummary,
    messageFolder: string,
    isSearchRow: boolean,
    event: React.SyntheticEvent,
  ) => Promise<void>
  handleMove: (
    message: MessageSummary,
    messageFolder: string,
    destFolder: string,
    kind: MoveKind,
    isSearchRow: boolean,
    event?: React.SyntheticEvent,
  ) => Promise<void>
  /** Set in Trash: Empty trash joins the folding actions. */
  onEmptyTrash?: () => void
}

/** An action that folds into More when the header is narrow: defined once, rendered
 * as an icon button when wide and as a menu item when narrow. */
interface FoldableAction {
  key: string
  label: string
  icon: ReactNode
  disabled: boolean
  run: (event: React.SyntheticEvent) => void
}

/** The list header's Empty trash button, also used when there is no toolbar. */
function EmptyTrashButton({ onClick, className }: { onClick: () => void; className?: string }) {
  return (
    <Button
      type="button"
      variant="ghost"
      size="xs"
      className={cn('text-muted-foreground hover:text-destructive', className)}
      onClick={onClick}
    >
      <Trash2Icon />
      Empty trash
    </Button>
  )
}

/** A compact, icon-only toolbar (Outlook-style) that lives in the header's own
 * title row rather than a separate stacked band — select-all on the left, action
 * icons on the right. Every button grays out (rather than the row disappearing) when
 * nothing is checked and nothing is open, via `toolbarActiveCount`.
 *
 * Select all, archive and delete always show. The rest (read, flag, move, Empty
 * trash) show as buttons while the header's container is at least 22rem wide — the
 * desktop list pane is 24rem with 0.75rem padding — and fold into More below that
 * (spec 015, contracts/layout.md). */
export function MessageListToolbar({
  specialFolders,
  allVisibleSelected,
  someVisibleSelected,
  onToggleSelectAllVisible,
  bulkModeActive,
  bulkPending,
  openMessage,
  toolbarActiveCount,
  showReadToggle,
  toolbarIsUnread,
  toolbarIsFlagged,
  isViewingArchive,
  isViewingTrash,
  moveDestinations,
  bulkMoveDest,
  setBulkMoveDest,
  handleBulkAction,
  requestBulkAction,
  handleToggleRead,
  handleToggleFlag,
  handleMove,
  onEmptyTrash,
}: MessageListToolbarProps) {
  const actionDisabled = toolbarActiveCount === 0 || bulkPending

  // Merged read/unread and flag/unflag into one toggle each — the direction (and its
  // icon/label) follows `toolbarIsUnread`/`toolbarIsFlagged`.
  const readAction: FoldableAction | null = showReadToggle
    ? {
        key: 'read',
        label: toolbarIsUnread ? 'Mark read' : 'Mark unread',
        icon: toolbarIsUnread ? <MailOpenIcon /> : <MailIcon />,
        disabled: actionDisabled,
        run: (event) =>
          bulkModeActive
            ? void handleBulkAction(toolbarIsUnread ? 'mark_read' : 'mark_unread')
            : openMessage &&
              void handleToggleRead(openMessage.message, openMessage.rowFolder, openMessage.isSearchRow, event),
      }
    : null
  const flagAction: FoldableAction = {
    key: 'flag',
    label: toolbarIsFlagged ? 'Unflag' : 'Flag',
    icon: toolbarIsFlagged ? <FlagOffIcon /> : <FlagIcon />,
    disabled: actionDisabled,
    run: (event) =>
      bulkModeActive
        ? void handleBulkAction(toolbarIsFlagged ? 'unflag' : 'flag')
        : openMessage &&
          void handleToggleFlag(openMessage.message, openMessage.rowFolder, openMessage.isSearchRow, event),
  }
  const foldedBeforeArchive = readAction ? [readAction, flagAction] : [flagAction]

  function moveTo(value: string) {
    setBulkMoveDest(value)
    if (bulkModeActive) {
      requestBulkAction('move', value)
    } else if (openMessage) {
      void handleMove(openMessage.message, openMessage.rowFolder, value, 'moved', openMessage.isSearchRow)
      setBulkMoveDest('')
    }
  }

  return (
    <>
      <Checkbox
        checked={allVisibleSelected}
        indeterminate={someVisibleSelected}
        onCheckedChange={onToggleSelectAllVisible}
        aria-label={allVisibleSelected ? 'Deselect all visible messages' : 'Select all visible messages'}
        // Room for its 44px tap target on a coarse pointer, clear of its neighbours.
        className="shrink-0 pointer-coarse:mx-3"
      />
      <div className="flex shrink-0 items-center gap-1">
        {foldedBeforeArchive.map((action) => (
          <ToolbarIconButton
            key={action.key}
            label={action.label}
            disabled={action.disabled}
            onClick={action.run}
            className="hidden @min-[22rem]:inline-flex"
          >
            {action.icon}
          </ToolbarIconButton>
        ))}
        {specialFolders?.archive && (
          <ToolbarIconButton
            label={isViewingArchive ? 'Unarchive' : 'Archive'}
            disabled={actionDisabled}
            onClick={(event) => {
              const destFolder = isViewingArchive ? 'INBOX' : (specialFolders.archive as string)
              if (bulkModeActive) {
                requestBulkAction('move', destFolder)
              } else if (openMessage) {
                void handleMove(
                  openMessage.message,
                  openMessage.rowFolder,
                  destFolder,
                  isViewingArchive ? 'unarchived' : 'archived',
                  openMessage.isSearchRow,
                  event,
                )
              }
            }}
          >
            {isViewingArchive ? <ArchiveRestoreIcon /> : <ArchiveIcon />}
          </ToolbarIconButton>
        )}
        {moveDestinations.length > 0 && (
          <Select
            value={bulkMoveDest}
            onValueChange={(value) => {
              if (value) moveTo(value)
            }}
            disabled={actionDisabled}
          >
            <SelectTrigger
              size="sm"
              aria-label="Move to folder"
              title="Move to folder"
              className="hidden h-7 gap-0.5 px-1.5 @min-[22rem]:flex pointer-coarse:h-11! pointer-coarse:min-w-11"
            >
              <FolderInputIcon className="size-4" />
              <SelectValue placeholder="Move to…" className="sr-only" />
            </SelectTrigger>
            <SelectContent>
              {moveDestinations.map((candidate) => (
                <SelectItem key={candidate.name} value={candidate.name}>
                  <span className="truncate">{candidate.name}</span>
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        )}
        {/* While viewing Trash itself, "Delete" (move to Trash) is meaningless —
            the message is already there. Restore (move back to Inbox) takes its
            place instead; Archive above still offers a second, distinct way out
            of Trash for anyone who'd rather file it than restore it to Inbox. */}
        {isViewingTrash ? (
          <ToolbarIconButton
            label="Restore"
            disabled={actionDisabled}
            onClick={(event) => {
              if (bulkModeActive) {
                requestBulkAction('move', 'INBOX')
              } else if (openMessage) {
                void handleMove(
                  openMessage.message,
                  openMessage.rowFolder,
                  'INBOX',
                  'unarchived',
                  openMessage.isSearchRow,
                  event,
                )
              }
            }}
          >
            <Undo2Icon />
          </ToolbarIconButton>
        ) : (
          specialFolders?.trash && (
            <ToolbarIconButton
              label="Delete"
              className="text-muted-foreground hover:text-destructive"
              disabled={actionDisabled}
              onClick={(event) => {
                if (bulkModeActive) {
                  requestBulkAction('delete')
                } else if (openMessage) {
                  void handleMove(
                    openMessage.message,
                    openMessage.rowFolder,
                    specialFolders.trash as string,
                    'deleted',
                    openMessage.isSearchRow,
                    event,
                  )
                }
              }}
            >
              <Trash2Icon />
            </ToolbarIconButton>
          )
        )}
      </div>
      {onEmptyTrash && <EmptyTrashButton onClick={onEmptyTrash} className="hidden @min-[22rem]:inline-flex" />}
      <DropdownMenu>
        <Tooltip>
          <TooltipTrigger
            render={
              <DropdownMenuTrigger
                render={
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-sm"
                    aria-label="More"
                    className="@min-[22rem]:hidden"
                  />
                }
              />
            }
          >
            <MoreVerticalIcon />
          </TooltipTrigger>
          <TooltipContent>More</TooltipContent>
        </Tooltip>
        <DropdownMenuContent align="end" className="w-auto">
          {foldedBeforeArchive.map((action) => (
            <DropdownMenuItem key={action.key} disabled={action.disabled} onClick={action.run}>
              {action.icon}
              {action.label}
            </DropdownMenuItem>
          ))}
          {moveDestinations.length > 0 && (
            <DropdownMenuSub>
              <DropdownMenuSubTrigger disabled={actionDisabled}>
                <FolderInputIcon />
                Move to
              </DropdownMenuSubTrigger>
              <DropdownMenuSubContent>
                {moveDestinations.map((candidate) => (
                  <DropdownMenuItem key={candidate.name} onClick={() => moveTo(candidate.name)}>
                    <span className="truncate">{candidate.name}</span>
                  </DropdownMenuItem>
                ))}
              </DropdownMenuSubContent>
            </DropdownMenuSub>
          )}
          {onEmptyTrash && (
            <>
              <DropdownMenuSeparator />
              <DropdownMenuItem variant="destructive" onClick={onEmptyTrash}>
                <Trash2Icon />
                Empty trash
              </DropdownMenuItem>
            </>
          )}
        </DropdownMenuContent>
      </DropdownMenu>
    </>
  )
}

export interface MessageListHeaderProps {
  folder: string
  bulkModeActive: boolean
  selectionSize: number
  bulkPending: boolean
  liveReconnecting?: boolean
  /** The phone's menu button, before the title. */
  menuButton?: ReactNode
  /** The action toolbar, or `false` when there is nothing visible to act on. */
  toolbar: ReactNode
  isViewingTrash: boolean
  onEmptyTrash: () => void
  searchQuery: string
  setSearchQuery: (value: string) => void
  trimmedSearchQuery: string
  searchScope: SearchScope
  setSearchScope: (scope: SearchScope) => void
}

export function MessageListHeader({
  folder,
  bulkModeActive,
  selectionSize,
  bulkPending,
  liveReconnecting,
  menuButton,
  toolbar,
  isViewingTrash,
  onEmptyTrash,
  searchQuery,
  setSearchQuery,
  trimmedSearchQuery,
  searchScope,
  setSearchScope,
}: MessageListHeaderProps) {
  return (
    <div className="flex flex-col gap-2 border-b p-3">
      <div className="flex items-center gap-2">
        {menuButton}
        {/* The container the toolbar folds by: the row beside the menu button. */}
        <div className="@container flex min-w-0 flex-1 items-center justify-between gap-2">
          {/* The folder name and the selection count share one slot rather than sitting
            side by side — at this pane's real width there isn't room for both plus a
            full icon toolbar without the two texts colliding (this replaced an
            earlier version that showed them together and overlapped). Selecting
            messages is itself a contextual mode, same as Outlook/Gmail swapping the
            list header for a selection bar, so replacing the title reads as "this
            header is now about your selection" rather than a lost label. */}
          {bulkModeActive ? (
            // `role="status"`/`aria-live="polite"` (same role the bottom message
            // already uses) — otherwise a screen-reader user checking boxes
            // gets no announcement that the count changed short of re-navigating to
            // the header by hand.
            <span role="status" aria-live="polite" className="min-w-0 flex-1 truncate text-sm font-semibold">
              {selectionSize} selected{bulkPending && ' — applying…'}
            </span>
          ) : (
            <h2 className="flex min-w-0 flex-1 items-baseline gap-2 truncate text-sm font-semibold">
              <span className="truncate">{folder}</span>
              {liveReconnecting && (
                // Live updates are down: the list may be out of date (FR-018).
                <span role="status" className="shrink-0 text-xs font-normal text-muted-foreground">
                  Reconnecting…
                </span>
              )}
            </h2>
          )}
          <div className="flex shrink-0 items-center gap-1">
            {toolbar}
            {/* With a toolbar, Empty trash is one of its folding actions. */}
            {isViewingTrash && !toolbar && <EmptyTrashButton onClick={onEmptyTrash} />}
          </div>
        </div>
      </div>
      <div className="relative">
        <SearchIcon className="pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-muted-foreground" />
        <Input
          type="search"
          placeholder="Search mail"
          value={searchQuery}
          onChange={(event) => setSearchQuery(event.target.value)}
          className="pr-7 pl-8"
          aria-label="Search mail"
        />
        {searchQuery !== '' && (
          <Button
            type="button"
            variant="ghost"
            size="icon-xs"
            aria-label="Clear search"
            onClick={() => setSearchQuery('')}
            className="absolute top-1/2 right-1 -translate-y-1/2 text-muted-foreground hover:text-foreground"
          >
            <XIcon />
          </Button>
        )}
      </div>
      {trimmedSearchQuery !== '' && (
        <div className="flex items-center gap-2">
          <Switch
            id="search-scope-toggle"
            size="sm"
            checked={searchScope === 'all_folders'}
            onCheckedChange={(checked) => setSearchScope(checked ? 'all_folders' : 'folder')}
          />
          <Label htmlFor="search-scope-toggle" className="text-xs font-normal text-muted-foreground">
            Search all folders
          </Label>
        </div>
      )}
    </div>
  )
}
