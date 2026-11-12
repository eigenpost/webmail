/** The list header: the folder name and search, or, while rows are ticked, the selection
 * bar with the bulk actions in its place. */
import type { ReactNode, Ref } from 'react'
import {
  ArchiveIcon,
  CheckCheckIcon,
  ArchiveRestoreIcon,
  FlagIcon,
  FlagOffIcon,
  FolderInputIcon,
  MailIcon,
  MailOpenIcon,
  MoreVerticalIcon,
  SearchIcon,
  ShieldAlertIcon,
  ShieldCheckIcon,
  Trash2Icon,
  Undo2Icon,
  XIcon,
} from 'lucide-react'
import type { Folder, SearchScope, SpecialFolders } from '@/lib/api-types'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSub,
  DropdownMenuSubContent,
  DropdownMenuSubTrigger,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'
import { formatCount, formatMessages } from '@/lib/format-count'
import { displayFolderName } from './helpers'
import { ToolbarIconButton } from '@/components/pane-toolbar'
import { UnavailableReason } from '@/components/unavailable-reason'
import { NO_ARCHIVE_FOLDER, NO_SPAM_FOLDER, NO_TRASH_FOLDER, UNAVAILABLE_ITEM } from '@/lib/unavailable'
import type { BulkActionKind } from './types'

/** Read, flag, spam and move stay out while the bar is narrow, and at 28rem rather than 22rem on
 * a coarse pointer, where six 44px actions would crush the count. */
const SHOWN_WHEN_ROOMY = 'hidden not-pointer-coarse:@min-[22rem]:inline-flex pointer-coarse:@min-[28rem]:inline-flex'
const HIDDEN_WHEN_ROOMY = 'not-pointer-coarse:@min-[22rem]:hidden pointer-coarse:@min-[28rem]:hidden'


export interface SelectionBarProps {
  specialFolders?: SpecialFolders | null
  /** Every folder, for display names in the Move menu. */
  folders?: Folder[] | null
  selectionSize: number
  allVisibleSelected: boolean
  someVisibleSelected: boolean
  onToggleSelectAllVisible: () => void
  bulkPending: boolean
  /** False when every ticked message is in Sent or Drafts, where read state means nothing. */
  showReadToggle: boolean
  toolbarIsUnread: boolean
  toolbarIsFlagged: boolean
  isViewingArchive: boolean
  isViewingTrash: boolean
  /** Spam (or Not spam, in Spam) for the folder shown; `null` hides it. */
  spam: { destFolder: string; kind: 'spam' | 'not_spam' } | null
  /** The account has no Spam folder: Report spam shows with its reason. */
  noSpamFolder: boolean
  moveDestinations: Folder[]
  handleBulkAction: (kind: BulkActionKind, destFolder?: string) => Promise<void>
  requestBulkAction: (kind: 'move' | 'delete', destFolder?: string) => void
  /** In Trash: Delete forever…, which asks first. */
  onDeleteForever: () => void
}

/** A bulk action that folds into More when the bar is narrow: defined once, rendered
 * as an icon button when wide and as a menu item when narrow. */
interface FoldableAction {
  key: string
  label: string
  icon: ReactNode
  run: () => void
  /** Why the account can't do this: shown disabled, with this reason. */
  unavailable?: string
}

/** Replaces the header's title row while one or more rows are ticked: select all (with
 * everything ticked, a click clears the selection), the count and the bulk actions. Archive, delete (or restore) always show; read,
 * flag, spam and move show while the bar's own container is at least 22rem wide (28rem on a
 * coarse pointer) and fold into More below that. */
export function SelectionBar({
  specialFolders,
  folders,
  selectionSize,
  allVisibleSelected,
  someVisibleSelected,
  onToggleSelectAllVisible,
  bulkPending,
  showReadToggle,
  toolbarIsUnread,
  toolbarIsFlagged,
  isViewingArchive,
  isViewingTrash,
  spam,
  noSpamFolder,
  moveDestinations,
  handleBulkAction,
  requestBulkAction,
  onDeleteForever,
}: SelectionBarProps) {
  // Read/unread and flag/unflag are one toggle each; the direction follows the selection.
  const readAction: FoldableAction | null = showReadToggle
    ? {
        key: 'read',
        label: toolbarIsUnread ? 'Mark as read' : 'Mark as unread',
        icon: toolbarIsUnread ? <MailOpenIcon /> : <MailIcon />,
        run: () => void handleBulkAction(toolbarIsUnread ? 'mark_read' : 'mark_unread'),
      }
    : null
  const flagAction: FoldableAction = {
    key: 'flag',
    label: toolbarIsFlagged ? 'Unflag' : 'Flag',
    icon: toolbarIsFlagged ? <FlagOffIcon /> : <FlagIcon />,
    run: () => void handleBulkAction(toolbarIsFlagged ? 'unflag' : 'flag'),
  }
  const spamAction: FoldableAction | null = spam
    ? {
        key: 'spam',
        label: spam.kind === 'spam' ? 'Report spam' : 'Not spam',
        icon: spam.kind === 'spam' ? <ShieldAlertIcon /> : <ShieldCheckIcon />,
        run: () => void handleBulkAction(spam.kind, spam.destFolder),
      }
    : noSpamFolder
      ? { key: 'spam', label: 'Report spam', icon: <ShieldAlertIcon />, run: () => undefined, unavailable: NO_SPAM_FOLDER }
      : null
  const folding = [readAction, flagAction, spamAction].filter((action) => action !== null)

  function moveTo(value: string) {
    requestBulkAction('move', value)
  }

  return (
    <>
      <Checkbox
        checked={allVisibleSelected}
        indeterminate={someVisibleSelected}
        onCheckedChange={onToggleSelectAllVisible}
        aria-label={allVisibleSelected ? 'Deselect all visible messages' : 'Select all visible messages'}
        // Room for its 44px tap target on a coarse pointer, clear of its neighbours.
        className="mx-1 shrink-0 pointer-coarse:mx-3"
      />
      {/* A live region so a screen reader hears the count change as boxes are ticked. */}
      <span role="status" aria-live="polite" className="min-w-0 flex-1 truncate text-sm font-semibold">
        {selectionSize} selected{bulkPending && ' — applying…'}
      </span>
      <div className="flex shrink-0 items-center gap-1">
        {folding.map((action) => (
          <ToolbarIconButton
            key={action.key}
            label={action.label}
            disabled={bulkPending}
            unavailable={action.unavailable}
            onClick={action.run}
            className={SHOWN_WHEN_ROOMY}
          >
            {action.icon}
          </ToolbarIconButton>
        ))}
        {moveDestinations.length > 0 && (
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
                        aria-label="Move to"
                        disabled={bulkPending}
                        className={SHOWN_WHEN_ROOMY}
                      />
                    }
                  />
                }
              >
                <FolderInputIcon />
              </TooltipTrigger>
              <TooltipContent>Move to</TooltipContent>
            </Tooltip>
            <DropdownMenuContent align="end" className="w-auto">
              {moveDestinations.map((candidate) => (
                <DropdownMenuItem key={candidate.name} title={candidate.name} onClick={() => moveTo(candidate.name)}>
                  <span className="truncate">{displayFolderName(candidate.name, folders)}</span>
                </DropdownMenuItem>
              ))}
            </DropdownMenuContent>
          </DropdownMenu>
        )}
        {specialFolders?.archive ? (
          <ToolbarIconButton
            label={isViewingArchive ? 'Unarchive' : 'Archive'}
            disabled={bulkPending}
            onClick={() => requestBulkAction('move', isViewingArchive ? 'INBOX' : (specialFolders.archive as string))}
          >
            {isViewingArchive ? <ArchiveRestoreIcon /> : <ArchiveIcon />}
          </ToolbarIconButton>
        ) : (
          specialFolders && (
            <ToolbarIconButton label="Archive" unavailable={NO_ARCHIVE_FOLDER}>
              <ArchiveIcon />
            </ToolbarIconButton>
          )
        )}
        {/* In Trash, moving to Trash means nothing: Restore (to Inbox) and Delete forever…
            take its place. */}
        {isViewingTrash ? (
          <>
            <ToolbarIconButton label="Restore" disabled={bulkPending} onClick={() => requestBulkAction('move', 'INBOX')}>
              <Undo2Icon />
            </ToolbarIconButton>
            <ToolbarIconButton
              label="Delete forever…"
              className="text-destructive hover:text-destructive"
              disabled={bulkPending}
              onClick={onDeleteForever}
            >
              <Trash2Icon />
            </ToolbarIconButton>
          </>
        ) : specialFolders?.trash ? (
          <ToolbarIconButton
            label="Delete"
            className="text-muted-foreground"
            disabled={bulkPending}
            onClick={() => requestBulkAction('delete')}
          >
            <Trash2Icon />
          </ToolbarIconButton>
        ) : (
          specialFolders && (
            <ToolbarIconButton label="Delete" unavailable={NO_TRASH_FOLDER}>
              <Trash2Icon />
            </ToolbarIconButton>
          )
        )}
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
                      className={HIDDEN_WHEN_ROOMY}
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
            {folding.map((action) => (
              <DropdownMenuItem
                key={action.key}
                disabled={bulkPending || action.unavailable !== undefined}
                className={action.unavailable ? UNAVAILABLE_ITEM : undefined}
                onClick={action.run}
              >
                {action.icon}
                {action.label}
                {action.unavailable && <UnavailableReason reason={action.unavailable} />}
              </DropdownMenuItem>
            ))}
            {moveDestinations.length > 0 && (
              <DropdownMenuSub>
                <DropdownMenuSubTrigger disabled={bulkPending}>
                  <FolderInputIcon />
                  Move to
                </DropdownMenuSubTrigger>
                <DropdownMenuSubContent>
                  {moveDestinations.map((candidate) => (
                    <DropdownMenuItem
                      key={candidate.name}
                      title={candidate.name}
                      onClick={() => moveTo(candidate.name)}
                    >
                      <span className="truncate">{displayFolderName(candidate.name, folders)}</span>
                    </DropdownMenuItem>
                  ))}
                </DropdownMenuSubContent>
              </DropdownMenuSub>
            )}
          </DropdownMenuContent>
        </DropdownMenu>
      </div>
    </>
  )
}

export interface MessageListHeaderProps {
  /** The folder's display name (`folderDisplayName`). */
  folderLabel: string
  /** The server name, shown as the title's tooltip when it differs. */
  folder: string
  liveReconnecting?: boolean
  /** The phone's menu button, before the title. */
  menuButton?: ReactNode
  /** The selection bar while rows are ticked; it replaces the title row in place. */
  selectionBar: ReactNode
  /** Set while viewing Trash or Spam: Empty, a whole-folder action, sits by the title
   * (specs/023). */
  onEmpty?: () => void
  /** The folder holds nothing: Empty is not offered. */
  emptyDisabled?: boolean
  /** Mark all as read, by the title; unset in Sent, Drafts and search results. */
  onMarkAllRead?: () => void
  /** Nothing is unread. */
  markAllReadDisabled?: boolean
  /** The folder's message count, after its name; absent during a search. */
  total?: number
  searchQuery: string
  setSearchQuery: (value: string) => void
  searchInputRef?: Ref<HTMLInputElement>
  /** Escape in the search field. */
  onSearchEscape?: () => void
  trimmedSearchQuery: string
  searchScope: SearchScope
  setSearchScope: (scope: SearchScope) => void
  /** Banners about this folder or account, between the bar and the search. */
  notices?: ReactNode
}

export function MessageListHeader({
  folderLabel,
  folder,
  liveReconnecting,
  menuButton,
  selectionBar,
  onEmpty,
  emptyDisabled = false,
  onMarkAllRead,
  markAllReadDisabled = false,
  total,
  searchQuery,
  setSearchQuery,
  searchInputRef,
  onSearchEscape,
  trimmedSearchQuery,
  searchScope,
  setSearchScope,
  notices,
}: MessageListHeaderProps) {
  return (
    <div className="flex shrink-0 flex-col">
      {/* The pane bar: fixed height, so swapping title and selection bar never moves the list
          and its line meets the message pane's. It is also the container the selection bar
          folds by. */}
      <div className="@container flex h-pane-bar min-w-0 shrink-0 items-center gap-1 border-b px-3">
        {selectionBar || (
          <>
            {menuButton}
            <h2
              className="flex min-w-0 flex-1 items-baseline gap-2 truncate pl-1 text-sm font-semibold"
              title={folderLabel === folder ? undefined : folder}
            >
              <span className="truncate">{folderLabel}</span>
              {/* Keeps the heading's name "Inbox 1,234 messages"; a flex container lays out
                  no space for it. */}
              {total !== undefined && ' '}
              {total !== undefined && (
                // Read as "1,234 messages"; a generic span can't carry an aria-label.
                <span className="shrink-0 text-xs font-normal text-muted-foreground tabular-nums">
                  <span aria-hidden="true">{formatCount(total)}</span>
                  <span className="sr-only">{formatMessages(total)}</span>
                </span>
              )}
              {liveReconnecting && (
                // Live updates are down: the list may be out of date.
                <span role="status" className="shrink-0 text-xs font-normal text-muted-foreground">
                  Reconnecting…
                </span>
              )}
            </h2>
            {onMarkAllRead && (
              <ToolbarIconButton label="Mark all as read" className="text-muted-foreground" disabled={markAllReadDisabled} onClick={onMarkAllRead}>
                <CheckCheckIcon />
              </ToolbarIconButton>
            )}
            {onEmpty && (
              <Button
                type="button"
                variant="ghost"
                size="xs"
                className="shrink-0 text-muted-foreground hover:text-destructive"
                disabled={emptyDisabled}
                onClick={onEmpty}
              >
                <Trash2Icon />
                {`Empty ${folderLabel}…`}
              </Button>
            )}
          </>
        )}
      </div>
      {notices}
      {/* Below the bar, at the same height as the open message's subject. */}
      <div className="flex flex-col gap-2 px-3 pt-3 pb-2 compact:gap-1.5 compact:pb-1.5">
        <div className="relative">
          <SearchIcon className="pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-muted-foreground" />
          <Input
            ref={searchInputRef}
            type="search"
            placeholder="Search mail"
            value={searchQuery}
            onChange={(event) => setSearchQuery(event.target.value)}
            onKeyDown={(event) => {
              if (event.key !== 'Escape' || event.nativeEvent.isComposing || !onSearchEscape) return
              // Instead of the browser's own clearing of a search field.
              event.preventDefault()
              onSearchEscape()
            }}
            // Only our clear button: hide the browser's own.
            className="pr-8 pl-8 pointer-coarse:pr-12 [&::-webkit-search-cancel-button]:appearance-none"
            aria-label="Search mail"
          />
          {searchQuery !== '' && (
            <Button
              type="button"
              variant="ghost"
              size="icon-xs"
              aria-label="Clear search"
              onClick={() => setSearchQuery('')}
              className="absolute top-1/2 right-1 -translate-y-1/2 text-muted-foreground hover:text-foreground pointer-coarse:right-0"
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
    </div>
  )
}
