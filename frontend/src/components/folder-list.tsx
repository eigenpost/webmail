/**
 * `FolderList` renders a column of icon-only `SidebarMenu` buttons on the icon rail
 * (`app-sidebar.tsx`) from the live folder list its parent (`App.tsx`) fetches via
 * `useFolders` — an icon per folder (from its role, `lib/folder-role.ts`) with its unread
 * count: on the collapsed rail a small count under the icon (never over it) plus a hover
 * tooltip for the name, expanded the name and the count beside it. Names are display
 * names (`folderDisplayName`); the server name stays the key, the value selected and,
 * when it differs, the label's `title`. An unreachable server says so; a refused
 * password says nothing here, since the mail screen shows its own card for it.
 *
 * Deliberately does *not* call `useFolders` itself: it used to, independently of
 * `App.tsx`'s own call for `specialFolders`, which meant the two could never observe
 * each other's `refetch()` — e.g. marking a message read in `message-list.tsx` had no
 * way to make *this* component's unseen-count badge update, since it was reading from
 * a completely separate fetch. `App.tsx` is now the one live `useFolders` call this
 * account's whole mailbox shell shares.
 */
import {
  ArchiveIcon,
  CalendarClockIcon,
  CircleAlertIcon,
  ExternalLinkIcon,
  FileTextIcon,
  FolderIcon,
  FolderPlusIcon,
  InboxIcon,
  MoreHorizontalIcon,
  SendIcon,
  ShieldAlertIcon,
  Trash2Icon,
  type LucideIcon,
} from 'lucide-react'
import { useEffect, useRef, useState, type DragEvent, type MouseEvent, type ReactElement } from 'react'
import type { ApiError } from '@/lib/api'
import { loadFailureCode } from '@/lib/load-failure'
import type { Folder, SpecialFolders } from '@eigenpost/api/types'
import { folderDisplayName, folderRole, isOwnFolder, junkFolderName, type FolderRole } from '@/lib/folder-role'
import { carries, FOLDER_DRAG_TYPE, MESSAGES_DRAG_TYPE } from '@/lib/drag'
import { whileDragging } from '@/lib/drag-cancel'
import { ActionSheet } from '@/components/action-sheet'
import { Button } from '@eigenpost/ui/components/button'
import { Skeleton } from '@eigenpost/ui/components/skeleton'
import { SidebarMenu, SidebarMenuBadge, SidebarMenuButton, SidebarMenuItem } from '@eigenpost/ui/components/sidebar'
import { RAIL_BUTTON, useIconRail } from '@/hooks/use-icon-rail'
import { usePreference } from '@/hooks/use-preference'
import { useTouch } from '@eigenpost/ui/hooks/use-touch'
import { useT } from '@/i18n'
import { ActionMenu, type MenuAction } from '@/components/action-menu'
import { UnavailableMenuItem } from '@eigenpost/ui/components/unavailable'
import { needingServer, useOfflineReason } from '@/context/connection-context'
import { ContextMenu, ContextMenuContent, ContextMenuItem, ContextMenuTrigger } from '@eigenpost/ui/components/context-menu'
import { folderMenuGroups, isSystemFolder, SUBSCRIBED_ATTRIBUTE, useFolderDialogs } from '@/components/folder-dialogs'
import { useFolderActions } from '@/hooks/use-folder-actions'
import { cn } from '@eigenpost/ui/lib/utils'

function noop() {}

/** The same test the row's own menu makes: two actions or more, and one that runs now or has
 * a reason to read. */
function hasMenu(groups: MenuAction[][]): boolean {
  const all = groups.flat()
  return all.length >= 2 && !all.every((action) => action.disabled && action.unavailableReason === undefined)
}

/** Folder menu items that need no server: a new tab reads the cache too, and the order is
 * the person's preference. */
const LOCAL_FOLDER_ACTIONS = ['tab', 'moveUp', 'moveDown']

export interface FolderListProps {
  folders: Folder[] | null
  loading: boolean
  error: ApiError | Error | null
  selectedFolder: string | null
  /** Each folder's URL: with it, folders are links (a plain click still goes through
   * `onSelectFolder`; a modified or middle click is the browser's). */
  folderHref?: (folderName: string) => string
  onSelectFolder: (folderName: string) => void
  /** Right-click: on a folder, Open in new tab and what `folderMenuGroups` offers; on the
   * space around them, New folder. With it, the person's own folders can also be dragged
   * into a new order. */
  menu?: FolderMenuProps
  /** Messages dragged from the list drop on a folder (`lib/drag.ts`). */
  messageDrop?: {
    accepts: (folder: Folder) => boolean
    drop: (folder: Folder) => void
  }
}

export interface FolderMenuProps {
  accountId: string
  specialFolders: SpecialFolders | null
  refetch: () => void
  onRenamed: (from: string, to: string) => void
  onRemoved: (name: string) => void
  /** Mark all as read through the message list, so the rows it shows follow. */
  onMarkAllRead: (folder: Folder) => void
  /** The server reports subscription: folders the person hid stay out of the list, and
   * the menu offers Hide and Show. */
  subscriptionKnown?: boolean
}

const ROLE_ICONS: Partial<Record<FolderRole, LucideIcon>> = {
  inbox: InboxIcon,
  sent: SendIcon,
  drafts: FileTextIcon,
  scheduled: CalendarClockIcon,
  trash: Trash2Icon,
  junk: ShieldAlertIcon,
  archive: ArchiveIcon,
}

/**
 * Unread counts show only on Inbox and the person's own folders. Mail can be unread
 * in Archive, Trash or Junk, and other clients can leave Sent or Drafts unread, but a
 * count there is noise.
 */
function showsUnreadCount(role: FolderRole | null): boolean {
  return role === 'inbox' || role === null
}

export function FolderList({
  folders: data,
  loading,
  error,
  selectedFolder,
  folderHref,
  onSelectFolder,
  menu,
  messageDrop,
}: FolderListProps) {
  const t = useT()
  const iconOnly = useIconRail()
  const touch = useTouch()
  // The folder whose actions show in the sheet; kept while it closes so its rows don't empty mid-slide.
  const [sheet, setSheet] = useState<{ folder: string; open: boolean } | null>(null)
  const offlineReason = useOfflineReason()
  // The folder a drag is over: messages land on it; a folder lands before or after it.
  const [over, setOver] = useState<{ name: string; edge?: 'before' | 'after' } | null>(null)
  const draggingFolder = useRef<string | null>(null)
  const stopFolderDrag = useRef<(() => void) | null>(null)
  const resetDrag = () => {
    stopFolderDrag.current = null
    draggingFolder.current = null
    setOver(null)
  }

  // Message drags start elsewhere and their own cancel knows nothing of this list, so a
  // swallowed dragleave (a screenshot, an app switch) would leave a folder lit. While one
  // is lit, any drag ending anywhere, or the window losing focus, puts it out.
  const highlighted = over !== null
  useEffect(() => {
    if (!highlighted) return
    const clear = () => setOver(null)
    const onVisibilityChange = () => {
      if (document.visibilityState === 'hidden') clear()
    }
    window.addEventListener('blur', clear)
    document.addEventListener('visibilitychange', onVisibilityChange)
    window.addEventListener('dragend', clear, true)
    window.addEventListener('drop', clear, true)
    return () => {
      window.removeEventListener('blur', clear)
      document.removeEventListener('visibilitychange', onVisibilityChange)
      window.removeEventListener('dragend', clear, true)
      window.removeEventListener('drop', clear, true)
    }
  }, [highlighted])

  // A folder drag still live when the list goes away drops its listeners with it.
  useEffect(() => () => stopFolderDrag.current?.(), [])
  const folderActions = useFolderActions(menu?.accountId ?? '', menu?.refetch ?? noop)
  const dialogs = useFolderDialogs({
    accountId: menu?.accountId ?? '',
    folders: data,
    specialFolders: menu?.specialFolders ?? null,
    actions: folderActions,
    refetch: menu?.refetch ?? noop,
    onRenamed: menu?.onRenamed,
    onRemoved: menu?.onRemoved,
  })
  const pendingFolder = folderActions.state.status === 'pending' ? folderActions.state.folder : null
  // Unread counts off: no badge and no count in the name.
  const unreadCounts = usePreference('unreadCounts')
  const subscriptionKnown = menu?.subscriptionKnown === true
  const rejects = menu?.specialFolders?.rejects ?? null
  // Hidden: one of the person's own the server says isn't subscribed.
  const hidden = (folder: Folder) =>
    subscriptionKnown && !folder.attributes.includes(SUBSCRIBED_ATTRIBUTE) && !isSystemFolder(folder, menu?.specialFolders ?? null)

  const groupsFor = (folder: Folder): MenuAction[][] =>
    menu
      ? [
          folderHref
            ? [{ id: 'tab', label: t('shell.folderList.openInNewTab'), icon: <ExternalLinkIcon />, run: () => window.open(folderHref(folder.name), '_blank', 'noopener') }]
            : [],
          ...folderMenuGroups(folder, menu.specialFolders, dialogs, pendingFolder === folder.name, {
            markAllRead: menu.onMarkAllRead,
            subscriptionKnown,
          }),
        ].map((group) => needingServer(group, offlineReason, LOCAL_FOLDER_ACTIONS))
      : []
  const sheetFolder = sheet === null ? undefined : data?.find((folder) => folder.name === sheet.folder)

  // The space around the folders answers a right-click with New folder. Rows have their
  // own menu, and the innermost one wins.
  const withSpaceMenu = (content: ReactElement) =>
    menu ? (
      <>
        <ContextMenu>
          <ContextMenuTrigger render={<div className="flex min-h-full flex-col" />}>{content}</ContextMenuTrigger>
          <ContextMenuContent>
            {offlineReason !== undefined ? (
              <UnavailableMenuItem reason={offlineReason} icon={<FolderPlusIcon />}>
                {t('shell.folderDialogs.newFolderMenu')}
              </UnavailableMenuItem>
            ) : (
              <ContextMenuItem onClick={dialogs.create}>
                <FolderPlusIcon />
                {t('shell.folderDialogs.newFolderMenu')}
              </ContextMenuItem>
            )}
          </ContextMenuContent>
        </ContextMenu>
        {dialogs.dialogs}
        {/* Outside the space's menu trigger: a long press inside the sheet must not bubble to it. */}
        <ActionSheet
          open={sheet?.open === true && sheetFolder !== undefined}
          onOpenChange={(open) => setSheet((current) => (current === null ? null : { ...current, open }))}
          groups={sheetFolder ? groupsFor(sheetFolder) : []}
          title={sheetFolder ? folderDisplayName(sheetFolder.name, folderRole(sheetFolder.name, sheetFolder.attributes, rejects)) : undefined}
        />
      </>
    ) : (
      content
    )

  // `loading`/`error` are only checked when there's no `data` yet: once a folder list
  // has loaded once, a `refetch()` (fired after every mark-read/unread, archive, or
  // delete, so the unseen badges below stay current) revalidates silently — it must
  // never flash the whole rail back to a loading skeleton, and a transient refetch
  // failure must not blank out an otherwise-good, already-visible rail either.
  if (!data) {
    if (loading) {
      return (
        <div className={cn('flex flex-col gap-2', iconOnly && 'items-center')} role="status">
          <span className="sr-only">{t('shell.folderList.loading')}</span>
          {Array.from({ length: 5 }).map((_, i) => (
            <Skeleton key={i} className={cn('h-9 shrink-0 rounded-md', iconOnly ? 'w-9' : 'w-full')} />
          ))}
        </div>
      )
    }

    if (error) {
      const code = loadFailureCode(error)
      // A refused password is fixed on the mail screen's own card; no second line here.
      if (code === 'reauth_required') return null
      const message = code === 'imap_unavailable' ? t('shell.folderList.serverUnreachable') : t('shell.folderList.loadFailed')
      // The rail has no room for words: an icon, named for screen readers and on hover.
      if (iconOnly) {
        return (
          <div className="flex justify-center p-2 text-destructive" role="alert" title={message}>
            <CircleAlertIcon className="size-4" aria-hidden="true" />
            <span className="sr-only">{message}</span>
          </div>
        )
      }
      return (
        <div className="p-3 text-sm text-destructive" role="alert">
          {message}
        </div>
      )
    }
  }

  if (!data || data.length === 0) {
    return withSpaceMenu(<div className="p-3 text-sm text-muted-foreground">{t('shell.folderList.empty')}</div>)
  }

  // \Noselect folders are pure hierarchy nodes, not real mailboxes — e.g.
  // Gmail's "[Gmail]" container, which groups "[Gmail]/All Mail",
  // "[Gmail]/Sent Mail", etc. but isn't selectable itself (confirmed live:
  // the backend now surfaces this via \Noselect even when a server, like
  // Gmail, doesn't report it on LIST but rejects STATUS/SELECT on it
  // anyway). Opening one would just error, so they're excluded from this
  // rail entirely rather than shown as a dead-end icon.
  // A hidden folder that is open stays listed, so it doesn't vanish under the person and
  // its menu can show it again.
  // Rejects is never listed: its mail shows as Refused inside Spam, so open, it is Spam that is current.
  const selectableFolders = data.filter(
    (folder) =>
      !folder.attributes.includes('\\Noselect') &&
      folderRole(folder.name, folder.attributes, rejects) !== 'rejects' &&
      (!hidden(folder) || folder.name === selectedFolder),
  )
  const rejectsOpen = data.some(
    (folder) => folder.name === selectedFolder && folderRole(folder.name, folder.attributes, rejects) === 'rejects',
  )
  const spamCurrent = rejectsOpen ? junkFolderName(data) : null

  if (selectableFolders.length === 0) {
    return withSpaceMenu(<div className="p-3 text-sm text-muted-foreground">{t('shell.folderList.empty')}</div>)
  }

  return withSpaceMenu(
    <SidebarMenu aria-label={t('shell.folderList.label')}>
      {selectableFolders.map((folder) => {
        const role = folderRole(folder.name, folder.attributes, rejects)
        const isSelected = folder.name === selectedFolder || folder.name === spamCurrent
        const Icon = (role && ROLE_ICONS[role]) ?? FolderIcon
        // Drafts shows how many there are (they are never unread), as most mail apps do.
        const drafts = role === 'drafts'
        const unread = unreadCounts ? (drafts ? folder.exists : showsUnreadCount(role) ? folder.unseen : 0) : 0
        const label = folderDisplayName(folder.name, role)
        const count = unread > 99 ? '99+' : String(unread)
        const menuGroups = groupsFor(folder)
        // A finger has no right-click and a long press is hard to discover, so touch gets a
        // visible button for the same actions. Not on the icon rail: there is no room beside the icon.
        const actionsButton = touch && !iconOnly && hasMenu(menuGroups)
        const sortable = menu !== undefined && isOwnFolder(folder, rejects)
        const overHere = over?.name === folder.name ? over : null
        return (
          <ActionMenu key={folder.name} groups={menuGroups}>
          <SidebarMenuItem
            className={cn(iconOnly && 'relative flex flex-col items-center')}
            onDragOver={(event) => {
              if (carries(event, MESSAGES_DRAG_TYPE) && messageDrop?.accepts(folder)) {
                event.preventDefault()
                event.dataTransfer.dropEffect = 'move'
                if (overHere?.edge !== undefined || overHere === null) setOver({ name: folder.name })
                return
              }
              const dragged = draggingFolder.current
              if (!carries(event, FOLDER_DRAG_TYPE) || !sortable || dragged === null || dragged === folder.name) return
              event.preventDefault()
              event.dataTransfer.dropEffect = 'move'
              const box = event.currentTarget.getBoundingClientRect()
              const edge = event.clientY < box.top + box.height / 2 ? 'before' : 'after'
              if (overHere?.edge !== edge) setOver({ name: folder.name, edge })
            }}
            onDragLeave={(event) => {
              if (!event.currentTarget.contains(event.relatedTarget as Node | null)) setOver(null)
            }}
            onDrop={(event) => {
              event.preventDefault()
              setOver(null)
              if (carries(event, MESSAGES_DRAG_TYPE)) {
                messageDrop?.drop(folder)
                return
              }
              const dragged = draggingFolder.current
              if (dragged === null || overHere?.edge === undefined) return
              const after = dialogs.order.own[dialogs.order.own.indexOf(folder.name) + 1] ?? null
              dialogs.order.move(dragged, overHere.edge === 'before' ? folder.name : after)
            }}
          >
            {overHere?.edge && (
              <span
                aria-hidden="true"
                className={cn(
                  'pointer-events-none absolute inset-x-1 z-10 h-0.5 rounded-full bg-primary',
                  overHere.edge === 'before' ? '-top-px' : '-bottom-px',
                )}
              />
            )}
            <SidebarMenuButton
              isActive={isSelected}
              aria-current={isSelected ? 'true' : undefined}
              aria-label={
                unread > 0
                  ? drafts
                    ? t('shell.folderList.drafts', { folder: label, count: unread })
                    : t('shell.folderList.unread', { folder: label, count: unread })
                  : label
              }
              render={folderHref ? <a href={folderHref(folder.name)} /> : undefined}
              onClick={(event: MouseEvent) => {
                if (folderHref && (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey)) {
                  return
                }
                event.preventDefault()
                onSelectFolder(folder.name)
              }}
              tooltip={{ children: label, hidden: !iconOnly }}
              // A folder of the person's own drags into a new place; the others keep the
              // link's own drag (its address).
              onDragStart={(event: DragEvent) => {
                if (!sortable) return
                draggingFolder.current = folder.name
                // dragend can be swallowed; this gives the drag other ways to end.
                stopFolderDrag.current = whileDragging(resetDrag, { native: true })
                event.dataTransfer.effectAllowed = 'move'
                event.dataTransfer.setData(FOLDER_DRAG_TYPE, folder.name)
              }}
              onDragEnd={() => {
                stopFolderDrag.current?.()
                resetDrag()
              }}
              className={cn(
                RAIL_BUTTON,
                'aria-[current=true]:rounded-s-none aria-[current=true]:shadow-[inset_3px_0_0_var(--selection-bar)] aria-[current=true]:rtl:shadow-[inset_-3px_0_0_var(--selection-bar)]',
                !iconOnly && 'compact:not-pointer-coarse:h-8',
                !iconOnly && unread > 0 && (actionsButton ? 'pe-20' : 'pe-10'),
                actionsButton && unread === 0 && 'pe-12',
                overHere && overHere.edge === undefined && 'bg-sidebar-accent text-sidebar-accent-foreground',
                hidden(folder) && 'text-muted-foreground',
              )}
            >
              <Icon />
              {!iconOnly && <span title={label !== folder.name ? folder.name : undefined}>{label}</span>}
            </SidebarMenuButton>
            {!iconOnly && unread > 0 && (
              <SidebarMenuBadge
                aria-hidden="true"
                className={cn(
                  actionsButton ? 'end-12' : 'end-1.5',
                  'text-xs',
                  drafts && 'font-normal text-muted-foreground',
                )}
              >
                {count}
              </SidebarMenuBadge>
            )}
            {actionsButton && (
              <Button
                type="button"
                variant="ghost"
                size="icon"
                aria-label={t('shell.folderList.moreActions', { folder: label })}
                aria-haspopup="dialog"
                className="absolute end-0 top-1/2 -translate-y-1/2 text-muted-foreground"
                onClick={() => setSheet({ folder: folder.name, open: true })}
              >
                <MoreHorizontalIcon />
              </Button>
            )}
            {iconOnly && unread > 0 && (
              <span
                aria-hidden="true"
                // On the icon's top-right corner, cut out from it by a ring in the rail's colour.
                className={cn(
                  'pointer-events-none absolute -top-1 end-0.5 flex h-4 min-w-4 items-center justify-center rounded-full px-1 text-[10px] leading-none tabular-nums ring-2 ring-sidebar',
                  drafts ? 'bg-muted text-muted-foreground' : 'bg-primary font-semibold text-primary-foreground',
                )}
              >
                {count}
              </span>
            )}
          </SidebarMenuItem>
          </ActionMenu>
        )
      })}
    </SidebarMenu>,
  )
}
