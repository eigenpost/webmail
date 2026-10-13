/**
 * `FolderList` renders a column of icon-only `SidebarMenu` buttons on the icon rail
 * (`app-sidebar.tsx`) from the live folder list its parent (`App.tsx`) fetches via
 * `useFolders` — an icon per folder (guessed from its name; IMAP servers don't
 * reliably expose SPECIAL-USE attributes this app can depend on), an unseen-count
 * badge, and a hover tooltip carrying the actual name, since the rail never shows
 * text. Error states are distinguished per `ApiErrorCode` (contracts/rest-api.md)
 * rather than shown as one generic message, since "server unreachable" and "please
 * sign in again" call for different user reactions.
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
  FileTextIcon,
  FolderIcon,
  InboxIcon,
  SendIcon,
  ShieldAlertIcon,
  Trash2Icon,
} from 'lucide-react'
import { ApiError } from '@/lib/api'
import type { Folder } from '@/lib/api-types'
import { Skeleton } from '@/components/ui/skeleton'
import { SidebarMenu, SidebarMenuButton, SidebarMenuItem } from '@/components/ui/sidebar'

export interface FolderListProps {
  folders: Folder[] | null
  loading: boolean
  error: ApiError | Error | null
  selectedFolder: string | null
  onSelectFolder: (folderName: string) => void
}

/** Best-effort icon guess from a folder's name — real servers vary wildly in naming
 * ("Trash" vs "Deleted Items" vs "Deleted Messages"), so this matches loosely rather
 * than relying on any single canonical name. */
function iconForFolder(name: string) {
  const lower = name.toLowerCase()
  if (lower === 'inbox') return InboxIcon
  if (lower.includes('sent')) return SendIcon
  if (lower.includes('draft')) return FileTextIcon
  if (lower.includes('trash') || lower.includes('deleted')) return Trash2Icon
  if (lower.includes('junk') || lower.includes('spam')) return ShieldAlertIcon
  if (lower.includes('archive')) return ArchiveIcon
  return FolderIcon
}

const SPECIAL_USE = ['\\Sent', '\\Drafts', '\\Trash', '\\Junk', '\\Archive', '\\All', '\\Flagged']

/**
 * Unread counts show only on INBOX and the person's own folders. Mail can be unread
 * in Archive, Trash or Junk, and other clients can leave Sent or Drafts unread, but a
 * count there is noise. A folder's role comes from its special-use attribute, else
 * from its name (many servers, Greenmail included, report no attributes).
 */
function showsUnreadCount(folder: Folder): boolean {
  if (folder.name.toLowerCase() === 'inbox') return true
  if (folder.attributes.some((a) => SPECIAL_USE.includes(a))) return false
  return iconForFolder(folder.name) === FolderIcon
}

export function FolderList({ folders: data, loading, error, selectedFolder, onSelectFolder }: FolderListProps) {
  // `loading`/`error` are only checked when there's no `data` yet: once a folder list
  // has loaded once, a `refetch()` (fired after every mark-read/unread, archive, or
  // delete, so the unseen badges below stay current) revalidates silently — it must
  // never flash the whole rail back to a loading skeleton, and a transient refetch
  // failure must not blank out an otherwise-good, already-visible rail either.
  if (!data) {
    if (loading) {
      return (
        <div className="flex flex-col items-center gap-2" role="status">
          <span className="sr-only">Loading folders…</span>
          {Array.from({ length: 5 }).map((_, i) => (
            <Skeleton key={i} className="size-9 shrink-0 rounded-md" />
          ))}
        </div>
      )
    }

    if (error) {
      const code = error instanceof ApiError ? error.code : undefined
      let message = 'Something went wrong loading folders.'
      if (code === 'imap_unavailable') {
        message = 'Server unreachable'
      } else if (code === 'reauth_required') {
        message = 'Sign in again'
      }
      return (
        <div className="p-3 text-sm text-destructive" role="alert">
          {message}
        </div>
      )
    }
  }

  if (!data || data.length === 0) {
    return <div className="p-3 text-sm text-muted-foreground">No folders</div>
  }

  // \Noselect folders are pure hierarchy nodes, not real mailboxes — e.g.
  // Gmail's "[Gmail]" container, which groups "[Gmail]/All Mail",
  // "[Gmail]/Sent Mail", etc. but isn't selectable itself (confirmed live:
  // the backend now surfaces this via \Noselect even when a server, like
  // Gmail, doesn't report it on LIST but rejects STATUS/SELECT on it
  // anyway). Opening one would just error, so they're excluded from this
  // rail entirely rather than shown as a dead-end icon.
  const selectableFolders = data.filter((folder) => !folder.attributes.includes('\\Noselect'))

  if (selectableFolders.length === 0) {
    return <div className="p-3 text-sm text-muted-foreground">No folders</div>
  }

  return (
    <SidebarMenu aria-label="Folders">
      {selectableFolders.map((folder) => {
        const isSelected = folder.name === selectedFolder
        const Icon = iconForFolder(folder.name)
        const unread = showsUnreadCount(folder) ? folder.unseen : 0
        return (
          <SidebarMenuItem key={folder.name}>
            <SidebarMenuButton
              isActive={isSelected}
              aria-current={isSelected ? 'true' : undefined}
              aria-label={unread > 0 ? `${folder.name}, ${unread} unread` : folder.name}
              onClick={() => onSelectFolder(folder.name)}
              tooltip={{ children: folder.name, hidden: false }}
              className="size-9 justify-center p-0"
            >
              <Icon />
            </SidebarMenuButton>
            {unread > 0 && (
              <span
                aria-hidden="true"
                className="pointer-events-none absolute -top-1 -right-1 flex h-4 min-w-4 items-center justify-center rounded-full bg-primary px-1 text-[10px] font-semibold text-primary-foreground tabular-nums"
              >
                {unread > 99 ? '99+' : unread}
              </span>
            )}
          </SidebarMenuItem>
        )
      })}
    </SidebarMenu>
  )
}
