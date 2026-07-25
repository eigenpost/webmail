/**
 * `FolderList` renders the live folder list for an account (via `useFolders`),
 * highlighting the selected folder and surfacing an unseen-count badge. Error states are
 * distinguished per `ApiErrorCode` (contracts/rest-api.md) rather than shown as one
 * generic message, since "server unreachable" and "please sign in again" call for
 * different user reactions.
 */
import { ApiError } from '@/lib/api'
import { useFolders } from '@/hooks/use-folders'
import { cn } from '@/lib/utils'

export interface FolderListProps {
  accountId: string
  selectedFolder: string | null
  onSelectFolder: (folderName: string) => void
}

export function FolderList({ accountId, selectedFolder, onSelectFolder }: FolderListProps) {
  const { data, error, loading } = useFolders(accountId)

  if (loading) {
    return (
      <div className="p-3 text-sm text-muted-foreground" role="status">
        Loading folders…
      </div>
    )
  }

  if (error) {
    const code = error instanceof ApiError ? error.code : undefined
    let message = 'Something went wrong loading folders.'
    if (code === 'imap_unavailable') {
      message = 'Mail server unreachable. There is a problem connecting to IMAP right now.'
    } else if (code === 'reauth_required') {
      message = 'Please sign in again to view your folders.'
    }
    return (
      <div className="p-3 text-sm text-destructive" role="alert">
        {message}
      </div>
    )
  }

  if (!data || data.length === 0) {
    return <div className="p-3 text-sm text-muted-foreground">No folders</div>
  }

  return (
    <ul className="flex flex-col" aria-label="Folders">
      {data.map((folder) => {
        const isSelected = folder.name === selectedFolder
        return (
          <li key={folder.name}>
            <button
              type="button"
              onClick={() => onSelectFolder(folder.name)}
              aria-current={isSelected ? 'true' : undefined}
              className={cn(
                'flex w-full items-center justify-between gap-2 rounded-lg px-2.5 py-1.5 text-left text-sm transition-colors hover:bg-muted',
                isSelected && 'bg-muted font-medium text-foreground',
              )}
            >
              <span className="truncate">{folder.name}</span>
              {folder.unseen > 0 && (
                <span className="inline-flex min-w-5 items-center justify-center rounded-full bg-primary px-1.5 py-0.5 text-xs font-medium text-primary-foreground">
                  {folder.unseen}
                </span>
              )}
            </button>
          </li>
        )
      })}
    </ul>
  )
}
