/**
 * `useFolderActions` wraps the five folder-mutation `api.ts` functions
 * (`createFolder`/`renameFolder`/`deleteFolder`/`subscribeFolder`/`unsubscribeFolder`)
 * behind `FolderMutationState`: `idle -> pending -> (idle | error)`,
 * with `error -> pending` on retry and `error -> idle` via `reset()` (user dismisses).
 *
 * On success, this hook calls the caller-supplied `refetch` (the one shared
 * `useFolders` call, per `folder-list.tsx`'s doc comment) so the sidebar picks up the
 * change — rename/delete/subscribe/unsubscribe return `204 No Content` with nothing to
 * merge locally, and even create's `201` body is intentionally not merged in directly,
 * so there is exactly one source of truth for "what's in the sidebar right now."
 *
 * On failure, `err.message` (the server's own rejection text, e.g. `protected_folder`/
 * `conflict`) is surfaced verbatim in `state.message` rather than a generic string —
 * FR-009/FR-012's "show the server's explanation, not a silent or generic failure."
 * `createFolder` additionally best-effort subscribes the newly-created folder
 * afterward (see the function body for why) so it's visible immediately regardless of
 * whether the IMAP server auto-subscribes new mailboxes on `CREATE` by default.
 */
import { useState } from 'react'
import { t } from '@/i18n'
import {
  ApiError,
  createFolder as createFolderRequest,
  deleteFolder as deleteFolderRequest,
  renameFolder as renameFolderRequest,
  subscribeFolder as subscribeFolderRequest,
  unsubscribeFolder as unsubscribeFolderRequest,
} from '@/lib/api'

export type FolderMutationKind = 'create' | 'rename' | 'delete' | 'subscribe' | 'unsubscribe'

export type FolderMutationState =
  | { status: 'idle' }
  | { status: 'pending'; kind: FolderMutationKind; folder: string }
  | { status: 'error'; kind: FolderMutationKind; folder: string; message: string }

/** What a mutation resolved to. `error` is what was thrown, for a caller that reports
 * the failure itself (e.g. in the bottom message) rather than from `state`. */
export type FolderMutationOutcome = { ok: true } | { ok: false; error: unknown }

export interface UseFolderActionsResult {
  state: FolderMutationState
  /** `parent: ''` creates a top-level folder; a nested one needs the parent's
   * `delimiter`. The failure is also in `state`. */
  createFolder: (parent: string, name: string, delimiter?: string) => Promise<FolderMutationOutcome>
  renameFolder: (folder: string, newName: string) => Promise<FolderMutationOutcome>
  deleteFolder: (folder: string) => Promise<FolderMutationOutcome>
  subscribeFolder: (folder: string) => Promise<FolderMutationOutcome>
  unsubscribeFolder: (folder: string) => Promise<FolderMutationOutcome>
  /** `error -> idle` — the user dismisses an error without retrying. */
  reset: () => void
}

export function useFolderActions(accountId: string, refetch: () => void): UseFolderActionsResult {
  const [state, setState] = useState<FolderMutationState>({ status: 'idle' })

  async function run(
    kind: FolderMutationKind,
    folder: string,
    action: () => Promise<void>,
  ): Promise<FolderMutationOutcome> {
    setState({ status: 'pending', kind, folder })
    try {
      await action()
      setState({ status: 'idle' })
      refetch()
      return { ok: true }
    } catch (err) {
      const message = err instanceof ApiError && err.message ? err.message : t('shell.folderActions.genericError')
      setState({ status: 'error', kind, folder, message })
      return { ok: false, error: err }
    }
  }

  return {
    state,
    createFolder: (parent, name, delimiter = '') =>
      run('create', name, async () => {
        await createFolderRequest(accountId, parent, name)
        // Best-effort: not every IMAP server auto-subscribes a mailbox it just
        // created (RFC 3501 only "SHOULD"), and folder-list.tsx hides unsubscribed
        // folders from the default rail view whenever it can tell subscription
        // state apart at all (research.md §3's sibling concern, applied to
        // subscription rather than protection) — so a create on such a server
        // could otherwise succeed but the new folder wouldn't appear anywhere.
        // A failure here must never surface as a failed *create* (the folder was
        // created); it's logged, not surfaced to `state`.
        // The server's reply names only the new leaf, so the full name is built here.
        try {
          await subscribeFolderRequest(accountId, parent ? parent + delimiter + name : name)
        } catch (err) {
          console.warn('Subscribe after create failed', err)
        }
      }),
    renameFolder: (folder, newName) => run('rename', folder, () => renameFolderRequest(accountId, folder, newName)),
    deleteFolder: (folder) => run('delete', folder, () => deleteFolderRequest(accountId, folder)),
    subscribeFolder: (folder) => run('subscribe', folder, () => subscribeFolderRequest(accountId, folder)),
    unsubscribeFolder: (folder) => run('unsubscribe', folder, () => unsubscribeFolderRequest(accountId, folder)),
    reset: () => setState({ status: 'idle' }),
  }
}
