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
  SearchIcon,
  Trash2Icon,
  Undo2Icon,
  XIcon,
} from 'lucide-react'
import type { Folder, MessageSummary, SearchScope, SpecialFolders } from '@/lib/api-types'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Switch } from '@/components/ui/switch'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'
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
}

/** A compact, icon-only toolbar (Outlook-style) that lives in the header's own
 * title row rather than a separate stacked band — select-all on the left, action
 * icons on the right. Every button grays out (rather than the row disappearing) when
 * nothing is checked and nothing is open, via `toolbarActiveCount`. */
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
}: MessageListToolbarProps) {
  return (
    <>
      <Checkbox
        checked={allVisibleSelected}
        indeterminate={someVisibleSelected}
        onCheckedChange={onToggleSelectAllVisible}
        aria-label={allVisibleSelected ? 'Deselect all visible messages' : 'Select all visible messages'}
        className="shrink-0"
      />
      <div className="flex shrink-0 items-center gap-1">
        {/* Merged read/unread and flag/unflag into one toggle button each — the
            direction (and its icon/label) follows `toolbarIsUnread`/`toolbarIsFlagged`
            rather than four separate always-rendered buttons, only two of
            which were ever actually actionable at once. */}
        {showReadToggle && (
          <ToolbarIconButton
            label={toolbarIsUnread ? 'Mark read' : 'Mark unread'}
            disabled={toolbarActiveCount === 0 || bulkPending}
            onClick={(event) =>
              bulkModeActive
                ? void handleBulkAction(toolbarIsUnread ? 'mark_read' : 'mark_unread')
                : openMessage &&
                  void handleToggleRead(openMessage.message, openMessage.rowFolder, openMessage.isSearchRow, event)
            }
          >
            {toolbarIsUnread ? <MailOpenIcon /> : <MailIcon />}
          </ToolbarIconButton>
        )}
        <ToolbarIconButton
          label={toolbarIsFlagged ? 'Unflag' : 'Flag'}
          disabled={toolbarActiveCount === 0 || bulkPending}
          onClick={(event) =>
            bulkModeActive
              ? void handleBulkAction(toolbarIsFlagged ? 'unflag' : 'flag')
              : openMessage &&
                void handleToggleFlag(openMessage.message, openMessage.rowFolder, openMessage.isSearchRow, event)
          }
        >
          {toolbarIsFlagged ? <FlagOffIcon /> : <FlagIcon />}
        </ToolbarIconButton>
        {specialFolders?.archive && (
          <ToolbarIconButton
            label={isViewingArchive ? 'Unarchive' : 'Archive'}
            disabled={toolbarActiveCount === 0 || bulkPending}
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
              if (!value) return
              setBulkMoveDest(value)
              if (bulkModeActive) {
                requestBulkAction('move', value)
              } else if (openMessage) {
                void handleMove(openMessage.message, openMessage.rowFolder, value, 'moved', openMessage.isSearchRow)
                setBulkMoveDest('')
              }
            }}
            disabled={toolbarActiveCount === 0 || bulkPending}
          >
            <SelectTrigger size="sm" aria-label="Move to folder" title="Move to folder" className="h-7 gap-0.5 px-1.5">
              <FolderInputIcon className="size-4" />
              <SelectValue placeholder="Move to…" className="sr-only" />
            </SelectTrigger>
            <SelectContent>
              {moveDestinations.map((candidate) => (
                <SelectItem key={candidate.name} value={candidate.name}>
                  {candidate.name}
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
            disabled={toolbarActiveCount === 0 || bulkPending}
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
              disabled={toolbarActiveCount === 0 || bulkPending}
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
      <div className="flex items-center justify-between gap-2">
        {menuButton}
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
          {isViewingTrash && (
            <Button
              type="button"
              variant="ghost"
              size="xs"
              className="text-muted-foreground hover:text-destructive"
              onClick={onEmptyTrash}
            >
              <Trash2Icon />
              {/* Icon only on phones, so the row fits 390 px. */}
              <span className="max-md:sr-only">Empty trash</span>
            </Button>
          )}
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
