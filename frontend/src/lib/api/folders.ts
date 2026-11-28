// Folder listing and management.
import type { Folder, FoldersResponse } from '@/lib/api-types'
import { DEFAULT_BASE_URL, authorizedFetch, throwApiError } from './core'

/**
 * GET /api/v1/accounts/{accountID}/folders
 *
 * Returns the full `FoldersResponse` (folders + `specialFolders`) rather than just the
 * `folders` array — `specialFolders` (message-actions plan) is computed server-side on
 * this same live call, so callers (`use-folders.ts`) get both without an extra round
 * trip and without re-deriving the SPECIAL-USE-or-name-fallback resolution client-side.
 */
export async function listFolders(
  accountId: string,
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<FoldersResponse> {
  const response = await authorizedFetch(
    `${baseUrl}/api/v1/accounts/${encodeURIComponent(accountId)}/folders`,
    {},
    baseUrl,
  )
  if (!response.ok) {
    await throwApiError(response)
  }
  return (await response.json()) as FoldersResponse
}

function foldersBaseUrl(accountId: string, baseUrl: string): string {
  return `${baseUrl}/api/v1/accounts/${encodeURIComponent(accountId)}/folders`
}

export function folderUrl(accountId: string, folder: string, baseUrl: string): string {
  return `${foldersBaseUrl(accountId, baseUrl)}/${encodeURIComponent(folder)}`
}

/**
 * POST /api/v1/accounts/{accountID}/folders
 *
 * Creates a new folder — `parent: ''` creates a top-level folder, a non-empty `parent`
 * nests under an existing one. Resolves with the created `Folder` (same shape `listFolders`
 * returns per-item) on `201 Created`. Throws `ApiError` with code `bad_request`
 * (empty/oversized name) or `conflict` (server-rejected name, e.g. already exists) —
 * `err.message` carries the server's own explanation verbatim.
 */
export async function createFolder(
  accountId: string,
  parent: string,
  name: string,
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<Folder> {
  const response = await authorizedFetch(
    foldersBaseUrl(accountId, baseUrl),
    {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ parent, name }),
    },
    baseUrl,
  )
  if (!response.ok) {
    await throwApiError(response)
  }
  return (await response.json()) as Folder
}

/**
 * PATCH /api/v1/accounts/{accountID}/folders/{folder}
 *
 * Renames `folder` to `newName`. Resolves on `204 No Content` — callers refetch
 * `useFolders` to see the change rather than this function returning an updated
 * `Folder` itself. Throws `ApiError` with code `protected_folder` (system/special-use
 * folder) or `conflict` (server-rejected new name); `err.message` carries the
 * server's own explanation verbatim.
 */
export async function renameFolder(
  accountId: string,
  folder: string,
  newName: string,
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<void> {
  const response = await authorizedFetch(
    folderUrl(accountId, folder, baseUrl),
    {
      method: 'PATCH',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ newName }),
    },
    baseUrl,
  )
  if (!response.ok) {
    await throwApiError(response)
  }
}

/**
 * DELETE /api/v1/accounts/{accountID}/folders/{folder}
 *
 * Deletes `folder`. Resolves on `204 No Content`. Throws `ApiError` with code
 * `protected_folder` the same way `renameFolder` does. The caller (`folder-list.tsx`)
 * is responsible for the confirmation step BEFORE calling this — this
 * function itself performs no confirmation of its own.
 */
export async function deleteFolder(
  accountId: string,
  folder: string,
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<void> {
  const response = await authorizedFetch(folderUrl(accountId, folder, baseUrl), { method: 'DELETE' }, baseUrl)
  if (!response.ok) {
    await throwApiError(response)
  }
}

/**
 * POST /api/v1/accounts/{accountID}/folders/{folder}/subscribe
 *
 * Subscribes `folder` — no request body. Resolves on `204 No Content`. Callers
 * refetch `useFolders` afterward to see the updated `"\Subscribed"` attribute rather
 * than this function returning an updated `Folder` itself.
 */
export async function subscribeFolder(
  accountId: string,
  folder: string,
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<void> {
  const response = await authorizedFetch(
    `${folderUrl(accountId, folder, baseUrl)}/subscribe`,
    { method: 'POST' },
    baseUrl,
  )
  if (!response.ok) {
    await throwApiError(response)
  }
}

/**
 * POST /api/v1/accounts/{accountID}/folders/{folder}/unsubscribe
 *
 * Unsubscribes `folder` — no request body. Resolves on `204 No Content`. Same
 * refetch-to-observe contract as `subscribeFolder`.
 */
export async function unsubscribeFolder(
  accountId: string,
  folder: string,
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<void> {
  const response = await authorizedFetch(
    `${folderUrl(accountId, folder, baseUrl)}/unsubscribe`,
    { method: 'POST' },
    baseUrl,
  )
  if (!response.ok) {
    await throwApiError(response)
  }
}
