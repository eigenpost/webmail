/** The list header: the folder name and search, or, while rows are ticked, the selection
 * bar with the bulk actions in its place. */
import type { ReactNode, Ref } from 'react'
import {
  ArchiveIcon,
  CheckCheckIcon,
  ChevronRightIcon,
  ArchiveRestoreIcon,
  BellIcon,
  BellOffIcon,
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
import type { Folder, SearchFilters, SearchScope, SpecialFolders } from '@eigenpost/api/types'
import { Button } from '@eigenpost/ui/components/button'
import { Checkbox } from '@eigenpost/ui/components/checkbox'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSub,
  DropdownMenuSubContent,
  DropdownMenuSubTrigger,
  DropdownMenuTrigger,
} from '@eigenpost/ui/components/dropdown-menu'
import { Input } from '@eigenpost/ui/components/input'
import { Label } from '@eigenpost/ui/components/label'
import { Switch } from '@eigenpost/ui/components/switch'
import { Tooltip, TooltipContent, TooltipTrigger } from '@eigenpost/ui/components/tooltip'
import { useOfflineReason } from '@/context/connection-context'
import { useTouch } from '@eigenpost/ui/hooks/use-touch'
import { useT } from '@/i18n'
import { formatCount } from '@/lib/format-count'
import { hasFilters } from '@/lib/mail-route'
import { FilterChips } from './filter-chips'
import { FilterPanel, type FilterPanelHandle } from './filter-panel'
import { displayFolderName } from './helpers'
import { PaneBottomBar, ToolbarIconButton } from '@/components/pane-toolbar'
import { paneCommand, type PaneAction } from '@/components/pane-action'
import { Unavailable, UnavailableIf, UnavailableMenuItem } from '@eigenpost/ui/components/unavailable'
import type { BulkActionKind } from './types'
import type { FolderLink } from './list'

/** Read, flag, spam and move stay out while the bar is narrow. */
const SHOWN_WHEN_ROOMY = 'hidden @min-[22rem]:inline-flex'
const HIDDEN_WHEN_ROOMY = '@min-[22rem]:hidden'


export interface SelectionBarProps {
  specialFolders?: SpecialFolders | null
  /** Every folder, for display names in the Move menu. */
  folders?: Folder[] | null
  selectionSize: number
  allVisibleSelected: boolean
  someVisibleSelected: boolean
  onToggleSelectAllVisible: () => void
  /** Unticks every row: the touch bar's close button. */
  onClear: () => void
  bulkPending: boolean
  /** False when every ticked message is in Sent or Drafts, where read state means nothing. */
  showReadToggle: boolean
  toolbarIsUnread: boolean
  toolbarIsFlagged: boolean
  isViewingArchive: boolean
  isViewingTrash: boolean
  /** Spam (or Not spam, in Spam) for the folder shown; `null` hides it. With no Spam
   * folder yet `destFolder` is empty and the action makes one. With `unavailableReason` it
   * shows disabled with that reason instead. */
  spam: { destFolder: string; kind: 'spam' | 'not_spam'; unavailableReason?: string } | null
  /** Mute or Unmute for ticked conversations; `null` when no conversation is ticked. It sits
   * after Flag, folding into More with it. */
  mute?: { muted: boolean; run: () => void; unavailableReason?: string } | null
  moveDestinations: Folder[]
  handleBulkAction: (kind: BulkActionKind, destFolder?: string) => Promise<void>
  requestBulkAction: (kind: 'move' | 'delete', destFolder?: string) => void
  /** Archive, or Unarchive in Archive; makes Archive first when the account has none. */
  onArchive: () => void
  /** In Trash: Delete forever…, which asks first. */
  onDeleteForever: () => void
}

/** What the bulk actions need; the bottom bar has no select all or close of its own. */
export type SelectionActionsProps = Omit<
  SelectionBarProps,
  'allVisibleSelected' | 'someVisibleSelected' | 'onToggleSelectAllVisible' | 'onClear'
>

/** Mute or Unmute, after Flag; offline it shows the offline reason unless it has its own. */
function useMuteAction({ mute }: SelectionActionsProps): FoldableAction | null {
  const t = useT()
  const offlineReason = useOfflineReason()
  if (!mute) return null
  return {
    key: 'mute',
    label: mute.muted ? t('list.actions.unmute') : t('list.actions.mute'),
    icon: mute.muted ? <BellIcon /> : <BellOffIcon />,
    run: mute.run,
    unavailableReason: mute.unavailableReason ?? offlineReason,
  }
}

/** `actions` with `extra` right after Flag. */
function afterFlag(actions: FoldableAction[], extra: FoldableAction | null): FoldableAction[] {
  if (extra === null) return actions
  const flag = actions.findIndex((action) => action.key === 'flag')
  return [...actions.slice(0, flag + 1), extra, ...actions.slice(flag + 1)]
}

/** A bulk action that folds into More when the bar is narrow: defined once, rendered
 * as an icon button when wide and as a menu item when narrow. */
interface FoldableAction {
  key: string
  label: string
  icon: ReactNode
  run: () => void
  /** Shown disabled with this reason, for an action the account can't do here. */
  unavailableReason?: string
}

/** Read, flag and spam, each defined once for the bar, More and the touch sheet. Offline, every
 * one shows the offline reason unless it already has its own. */
function useFoldingActions({
  showReadToggle,
  toolbarIsUnread,
  toolbarIsFlagged,
  spam,
  handleBulkAction,
}: SelectionActionsProps): FoldableAction[] {
  const t = useT()
  // Every bulk action changes mail on the server.
  const offlineReason = useOfflineReason()
  // Read/unread and flag/unflag are one toggle each; the direction follows the selection.
  const readAction: FoldableAction | null = showReadToggle
    ? {
        key: 'read',
        label: toolbarIsUnread ? t('list.actions.markRead') : t('list.actions.markUnread'),
        icon: toolbarIsUnread ? <MailOpenIcon /> : <MailIcon />,
        run: () => void handleBulkAction(toolbarIsUnread ? 'mark_read' : 'mark_unread'),
      }
    : null
  const flagAction: FoldableAction = {
    key: 'flag',
    label: toolbarIsFlagged ? t('list.actions.unflag') : t('list.actions.flag'),
    icon: toolbarIsFlagged ? <FlagOffIcon /> : <FlagIcon />,
    run: () => void handleBulkAction(toolbarIsFlagged ? 'unflag' : 'flag'),
  }
  const spamAction: FoldableAction | null = spam
    ? {
        key: 'spam',
        label: spam.kind === 'spam' ? t('list.actions.reportSpam') : t('list.actions.notSpam'),
        icon: spam.kind === 'spam' ? <ShieldAlertIcon /> : <ShieldCheckIcon />,
        run: () => void handleBulkAction(spam.kind, spam.destFolder),
        unavailableReason: spam.unavailableReason,
      }
    : null
  return [readAction, flagAction, spamAction]
    .filter((action) => action !== null)
    .map((action) => (action.unavailableReason === undefined && offlineReason !== undefined ? { ...action, unavailableReason: offlineReason } : action))
}

/** Replaces the header's title row while one or more rows are ticked: select all (with
 * everything ticked, a click clears the selection), the count and the bulk actions. Archive, delete (or restore) always show; read,
 * flag, mute, spam and move show while the bar's own container is at least 22rem wide and fold into
 * More below that. On touch the actions sit in `SelectionBottomBar` instead, where the thumb is,
 * and this keeps select all, the count and a close button. */
export function SelectionBar(props: SelectionBarProps) {
  const {
    specialFolders,
    folders,
    selectionSize,
    allVisibleSelected,
    someVisibleSelected,
    onToggleSelectAllVisible,
    onClear,
    bulkPending,
    isViewingArchive,
    isViewingTrash,
    moveDestinations,
    requestBulkAction,
    onArchive,
    onDeleteForever,
  } = props
  const t = useT()
  const offlineReason = useOfflineReason()
  const folding = useFoldingActions(props)
  const mute = useMuteAction(props)
  const touch = useTouch()

  function moveTo(value: string) {
    requestBulkAction('move', value)
  }

  function moreItem(action: FoldableAction) {
    return action.unavailableReason !== undefined ? (
      <UnavailableMenuItem key={action.key} reason={action.unavailableReason} icon={action.icon}>
        {action.label}
      </UnavailableMenuItem>
    ) : (
      <DropdownMenuItem key={action.key} disabled={bulkPending} onClick={action.run}>
        {action.icon}
        {action.label}
      </DropdownMenuItem>
    )
  }

  /** More, shown with `className`: on a narrow bar it holds what folded. */
  function moreMenu(className: string, children: ReactNode) {
    return (
      <DropdownMenu>
        <Tooltip>
          <TooltipTrigger
            render={
              <DropdownMenuTrigger
                render={
                  <Button type="button" variant="ghost" size="icon-sm" aria-label={t('list.actions.more')} className={className} />
                }
              />
            }
          >
            <MoreVerticalIcon />
          </TooltipTrigger>
          <TooltipContent>{t('list.actions.more')}</TooltipContent>
        </Tooltip>
        <DropdownMenuContent align="end" className="w-auto">
          {children}
        </DropdownMenuContent>
      </DropdownMenu>
    )
  }

  const count = (
    // A live region so a screen reader hears the count change as boxes are ticked.
    <span role="status" aria-live="polite" className="min-w-0 flex-1 truncate text-sm font-semibold">
      {bulkPending
        ? t('list.toolbar.selectedApplying', { count: selectionSize })
        : t('list.toolbar.selected', { count: selectionSize })}
    </span>
  )
  const selectAll = (
    <Checkbox
      checked={allVisibleSelected}
      indeterminate={someVisibleSelected}
      onCheckedChange={onToggleSelectAllVisible}
      aria-label={allVisibleSelected ? t('list.toolbar.deselectAllVisible') : t('list.toolbar.selectAllVisible')}
      // Room for its 44px tap target on a coarse pointer, clear of its neighbours.
      className="mx-1 shrink-0 pointer-coarse:mx-3"
    />
  )

  if (touch) {
    return (
      <>
        {selectAll}
        {count}
        <Button type="button" variant="ghost" size="icon-sm" aria-label={t('common.close')} onClick={onClear} className="shrink-0">
          <XIcon />
        </Button>
      </>
    )
  }

  return (
    <>
      {selectAll}
      {count}
      <div className="flex shrink-0 items-center gap-1">
        {afterFlag(folding, mute).map((action) =>
          action.unavailableReason !== undefined ? (
            // The reason takes the tooltip's place; the label stays the accessible name.
            <Unavailable key={action.key} reason={action.unavailableReason}>
              <Button type="button" variant="ghost" size="icon-sm" aria-label={action.label} className={SHOWN_WHEN_ROOMY}>
                {action.icon}
              </Button>
            </Unavailable>
          ) : (
            <ToolbarIconButton
              key={action.key}
              label={action.label}
              disabled={bulkPending}
              onClick={action.run}
              className={SHOWN_WHEN_ROOMY}
            >
              {action.icon}
            </ToolbarIconButton>
          ),
        )}
        {moveDestinations.length > 0 && offlineReason !== undefined && (
          <ToolbarIconButton label={t('list.actions.moveTo')} unavailableReason={offlineReason} className={SHOWN_WHEN_ROOMY}>
            <FolderInputIcon />
          </ToolbarIconButton>
        )}
        {moveDestinations.length > 0 && offlineReason === undefined && (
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
                        aria-label={t('list.actions.moveTo')}
                        disabled={bulkPending}
                        className={SHOWN_WHEN_ROOMY}
                      />
                    }
                  />
                }
              >
                <FolderInputIcon />
              </TooltipTrigger>
              <TooltipContent>{t('list.actions.moveTo')}</TooltipContent>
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
        {specialFolders && !isViewingTrash && (
          <ToolbarIconButton
            label={isViewingArchive ? t('list.actions.unarchive') : t('list.actions.archive')}
            disabled={bulkPending}
            onClick={onArchive}
            unavailableReason={offlineReason}
          >
            {isViewingArchive ? <ArchiveRestoreIcon /> : <ArchiveIcon />}
          </ToolbarIconButton>
        )}
        {/* In Trash, moving to Trash means nothing: Restore (to Inbox) and Delete forever…
            take its place. */}
        {isViewingTrash ? (
          <>
            <ToolbarIconButton
              label={t('list.actions.restore')}
              disabled={bulkPending}
              onClick={() => requestBulkAction('move', 'INBOX')}
              unavailableReason={offlineReason}
            >
              <Undo2Icon className="rtl:-scale-x-100" />
            </ToolbarIconButton>
            <ToolbarIconButton
              label={t('list.actions.deleteForever')}
              className="text-destructive hover:text-destructive"
              disabled={bulkPending}
              onClick={onDeleteForever}
              unavailableReason={offlineReason}
            >
              <Trash2Icon />
            </ToolbarIconButton>
          </>
        ) : (
          specialFolders && (
            <ToolbarIconButton
              label={t('common.delete')}
              className="text-muted-foreground"
              disabled={bulkPending}
              onClick={() => requestBulkAction('delete')}
              unavailableReason={offlineReason}
            >
              <Trash2Icon />
            </ToolbarIconButton>
          )
        )}
        {moreMenu(
          HIDDEN_WHEN_ROOMY,
          <>
            {afterFlag(folding, mute).map(moreItem)}
            {moveDestinations.length > 0 && offlineReason !== undefined && (
              <UnavailableMenuItem reason={offlineReason} icon={<FolderInputIcon />}>
                {t('list.actions.moveTo')}
              </UnavailableMenuItem>
            )}
            {moveDestinations.length > 0 && offlineReason === undefined && (
              <DropdownMenuSub>
                <DropdownMenuSubTrigger disabled={bulkPending}>
                  <FolderInputIcon />
                  {t('list.actions.moveTo')}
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
          </>,
        )}
      </div>
    </>
  )
}

/** The bulk actions at the bottom of the list on touch, like the open message's bar: Archive (or
 * Unarchive, or Restore in Trash), Delete (Delete forever in Trash), Read or Unread, and More with
 * the rest, Move to as a page of folders. */
export function SelectionBottomBar(props: SelectionActionsProps) {
  const {
    specialFolders,
    folders,
    selectionSize,
    bulkPending,
    isViewingArchive,
    isViewingTrash,
    moveDestinations,
    requestBulkAction,
    onArchive,
    onDeleteForever,
  } = props
  const t = useT()
  const offlineReason = useOfflineReason()
  const folding = useFoldingActions(props)
  const mute = useMuteAction(props)
  const options = { disabled: bulkPending, unavailableReason: offlineReason }

  const actions: PaneAction[] = []
  if (isViewingTrash) {
    actions.push(
      paneCommand('restore', t('list.actions.restore'), <Undo2Icon className="rtl:-scale-x-100" />, () =>
        requestBulkAction('move', 'INBOX'), options),
      paneCommand('delete', t('list.actions.deleteForever'), <Trash2Icon />, onDeleteForever, {
        ...options,
        destructive: true,
      }),
    )
  } else if (specialFolders) {
    actions.push(
      paneCommand(
        'archive',
        isViewingArchive ? t('list.actions.unarchive') : t('list.actions.archive'),
        isViewingArchive ? <ArchiveRestoreIcon /> : <ArchiveIcon />,
        onArchive,
        options,
      ),
      paneCommand('delete', t('common.delete'), <Trash2Icon />, () => requestBulkAction('delete'), options),
    )
  }
  const asPane = (action: FoldableAction) =>
    paneCommand(action.key, action.label, action.icon, action.run, {
      disabled: bulkPending,
      unavailableReason: action.unavailableReason,
    })
  const read = folding.find((action) => action.key === 'read')
  if (read) actions.push(asPane(read))

  const marks = afterFlag(
    folding.filter((action) => action.key === 'flag'),
    mute,
  ).map(asPane)
  const filing: PaneAction[] = folding.filter((action) => action.key === 'spam').map(asPane)
  if (moveDestinations.length > 0) {
    filing.unshift({
      kind: 'folders',
      id: 'move',
      label: t('list.actions.moveTo'),
      icon: <FolderInputIcon />,
      ...options,
      destinations: moveDestinations.map((candidate) => ({
        value: candidate.name,
        label: displayFolderName(candidate.name, folders),
      })),
      onPick: (value) => requestBulkAction('move', value),
    })
  }
  const menuGroups = [marks, filing].filter((group) => group.length > 0)

  return (
    <PaneBottomBar
      label={t('list.toolbar.selected', { count: selectionSize })}
      actions={actions}
      menuGroups={menuGroups.length > 0 ? menuGroups : null}
    />
  )
}

export interface MessageListHeaderProps {
  /** The folder's display name (`folderDisplayName`). */
  folderLabel: string
  /** The server name, shown as the title's tooltip when it differs. */
  folder: string
  /** The folder this one is shown inside (Spam, for Refused): the title reads "Spam › Refused",
   * "Spam" a link back. */
  parent?: FolderLink
  liveReconnecting?: boolean
  /** The phone's menu button, before the title. */
  menuButton?: ReactNode
  /** At the bar's end, beside the title or the selection bar. */
  endButton?: ReactNode
  /** The selection bar while rows are ticked; it replaces the title row in place. */
  selectionBar: ReactNode
  /** Set while viewing Trash or Spam: Empty, a whole-folder action, sits by the title. */
  onEmpty?: () => void
  /** The folder holds nothing: Empty is not offered. */
  emptyDisabled?: boolean
  /** Mark all as read, by the title, while the folder has unread mail. */
  onMarkAllRead?: () => void
  /** The folder list's number for this folder (unread, or drafts in Drafts), after its name, and
   * the heading's spoken name with it; absent when there is none or during a search. */
  count?: { value: number; label: string }
  searchQuery: string
  setSearchQuery: (value: string) => void
  searchInputRef?: Ref<HTMLInputElement>
  filterPanelRef?: Ref<FilterPanelHandle>
  /** Escape in the search field. */
  onSearchEscape?: () => void
  trimmedSearchQuery: string
  searchScope: SearchScope
  setSearchScope: (scope: SearchScope) => void
  /** The filters on, from the address; `undefined` when none. */
  searchFilters?: SearchFilters
  setSearchFilters: (next: SearchFilters | undefined) => void
  /** Banners about this folder or account, between the bar and the search. */
  notices?: ReactNode
}

export function MessageListHeader({
  folderLabel,
  folder,
  parent,
  liveReconnecting,
  menuButton,
  endButton,
  selectionBar,
  onEmpty,
  emptyDisabled = false,
  onMarkAllRead,
  count,
  searchQuery,
  setSearchQuery,
  searchInputRef,
  filterPanelRef,
  onSearchEscape,
  trimmedSearchQuery,
  searchScope,
  setSearchScope,
  searchFilters,
  setSearchFilters,
  notices,
}: MessageListHeaderProps) {
  const t = useT()
  // Search, Mark all as read and Empty all ask the server.
  const offlineReason = useOfflineReason()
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
              className="flex min-w-0 flex-1 items-baseline gap-2 truncate ps-1 text-sm font-semibold"
              title={folderLabel === folder ? undefined : folder}
            >
              {/* With a number the heading is read as the folder list reads the folder, "Inbox,
                  77 unread": the visible name and number stand aside for that phrase. */}
              {parent && (
                <>
                  <a
                    href={parent.href}
                    onClick={(event) => {
                      if (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return
                      event.preventDefault()
                      parent.onOpen()
                    }}
                    className="-mx-1 shrink-0 self-center rounded-sm px-1 font-normal text-muted-foreground outline-ring hover:text-foreground focus-visible:outline-2 pointer-coarse:py-3"
                  >
                    {parent.label}
                  </a>
                  <ChevronRightIcon className="size-3.5 shrink-0 self-center text-muted-foreground rtl:-scale-x-100" aria-hidden="true" />
                </>
              )}
              <span className="truncate" aria-hidden={count === undefined ? undefined : true}>
                {folderLabel}
              </span>
              {count !== undefined && (
                <span aria-hidden="true" className="shrink-0 text-xs font-normal text-muted-foreground tabular-nums">
                  {formatCount(count.value)}
                </span>
              )}
              {count !== undefined && <span className="sr-only">{count.label}</span>}
              {liveReconnecting && (
                // Live updates are down: the list may be out of date.
                <span role="status" className="shrink-0 text-xs font-normal text-muted-foreground">
                  {t('list.toolbar.reconnecting')}
                </span>
              )}
            </h2>
            {onMarkAllRead && (
              <UnavailableIf reason={offlineReason}>
                <Button
                  type="button"
                  variant="ghost"
                  size="xs"
                  className="shrink-0 text-muted-foreground hover:text-foreground"
                  onClick={onMarkAllRead}
                >
                  <CheckCheckIcon />
                  {t('list.toolbar.markAllRead')}
                </Button>
              </UnavailableIf>
            )}
            {onEmpty && (
              <UnavailableIf reason={emptyDisabled ? undefined : offlineReason}>
                <Button
                  type="button"
                  variant="ghost"
                  size="xs"
                  className="shrink-0 text-muted-foreground hover:text-destructive"
                  disabled={emptyDisabled}
                  onClick={onEmpty}
                >
                  <Trash2Icon />
                  {t('list.toolbar.empty', { folder: folderLabel })}
                </Button>
              </UnavailableIf>
            )}
          </>
        )}
        {endButton}
      </div>
      {notices}
      {/* Below the bar, at the same height as the open message's subject. */}
      <div className="flex flex-col gap-2 px-3 pt-3 pb-2 compact:gap-1.5 compact:pb-1.5">
        <div className="flex items-center gap-1">
          <div className="relative min-w-0 flex-1">
            <SearchIcon className="pointer-events-none absolute top-1/2 start-2.5 size-4 -translate-y-1/2 text-muted-foreground" />
            {/* Offline it can't search, but stays reachable so focus finds the reason; a search
                already shown can still be cleared. */}
            <UnavailableIf reason={offlineReason}>
              <Input
                ref={searchInputRef}
                type="search"
                placeholder={t('list.toolbar.search')}
                value={searchQuery}
                readOnly={offlineReason !== undefined}
                onChange={(event) => setSearchQuery(event.target.value)}
                onKeyDown={(event) => {
                  if (event.key !== 'Escape' || event.nativeEvent.isComposing || !onSearchEscape) return
                  // Instead of the browser's own clearing of a search field.
                  event.preventDefault()
                  onSearchEscape()
                }}
                // Only our clear button: hide the browser's own.
                className="pe-8 ps-8 pointer-coarse:pe-12 [&::-webkit-search-cancel-button]:appearance-none"
                aria-label={t('list.toolbar.search')}
              />
            </UnavailableIf>
            {searchQuery !== '' && (
              <Button
                type="button"
                variant="ghost"
                size="icon-xs"
                aria-label={t('list.toolbar.clearSearch')}
                onClick={() => setSearchQuery('')}
                className="absolute top-1/2 end-1 -translate-y-1/2 text-muted-foreground hover:text-foreground pointer-coarse:end-0"
              >
                <XIcon />
              </Button>
            )}
          </div>
          <FilterPanel
            filters={searchFilters}
            onChange={setSearchFilters}
            unavailableReason={offlineReason}
            handleRef={filterPanelRef}
          />
        </div>
        <FilterChips filters={searchFilters} onChange={setSearchFilters} />
        {(trimmedSearchQuery !== '' || hasFilters(searchFilters)) && (
          <div className="flex items-center gap-2">
            <Switch
              id="search-scope-toggle"
              size="sm"
              checked={searchScope === 'all_folders'}
              onCheckedChange={(checked) => setSearchScope(checked ? 'all_folders' : 'folder')}
            />
            <Label htmlFor="search-scope-toggle" className="text-xs font-normal text-muted-foreground">
              {t('list.toolbar.searchAllFolders')}
            </Label>
          </div>
        )}
      </div>
    </div>
  )
}

