import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import {
  activateScript,
  addAccount,
  addAccountByEmail,
  adminDisableTwoFactor,
  ApiError,
  authorizedFetch,
  BULK_ACTION_MAX_TARGETS,
  bulkMessageAction,
  completeTwoFactorLogin,
  copyMessage,
  createFolder,
  deleteFolder,
  deleteScript,
  DEACTIVATE_ALL_SCRIPT_NAME,
  disableTwoFactor,
  downloadAuthorizedFile,
  enrollTwoFactor,
  fetchBodyPartUrl,
  getAccessToken,
  getScript,
  getSession,
  listAccounts,
  listFolders,
  fetchPreviews,
  listMessages,
  listMessagesByUid,
  listRecoveryActions,
  listTrustedSenders,
  listScripts,
  login,
  logout,
  moveMessage,
  permanentlyDeleteMessage,
  putScript,
  regenerateRecoveryCodes,
  removeAccount,
  renameFolder,
  saveDraft,
  searchMessages,
  sendMessage,
  setAccessToken,
  setConnectionReporter,
  setImapioReporter,
  setMessageFlags,
  setSessionRefreshHandlers,
  trustSender,
  untrustSender,
  subscribeFolder,
  unsubscribeFolder,
  updateAccountCredentials,
  verifyTwoFactor,
  type ConnectionReport,
} from '@/lib/api'
import type {
  AccountConfigRequest,
  AccountListItem,
  BulkActionRequest,
  BulkActionResultItem,
  Folder,
  LoginRequest,
  LoginResult,
  MessageSummary,
  RecoveryActionRow,
  ScriptSummary,
  SearchResult,
  SendMessageResponse,
  SessionResponse,
  SieveScript,
} from '@/lib/api-types'

const BASE_URL = 'http://localhost:8080'

function jsonResponse(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  })
}

describe('api.ts', () => {
  beforeEach(() => {
    vi.stubGlobal('fetch', vi.fn())
    setAccessToken(null)
    setSessionRefreshHandlers(null)
  })

  afterEach(() => {
    vi.unstubAllGlobals()
    setAccessToken(null)
    setSessionRefreshHandlers(null)
  })

  describe('listFolders', () => {
    it('builds the correct URL and parses folders + specialFolders from a 200 response', async () => {
      const folders: Folder[] = [
        {
          name: 'INBOX',
          delimiter: '/',
          attributes: ['\\HasNoChildren'],
          uidValidity: 12345,
          exists: 42,
          unseen: 3,
          uidNext: 1,
        },
      ]
      const specialFolders = { trash: 'Trash', archive: null }
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(200, { folders, specialFolders }))

      const result = await listFolders('acct-1', BASE_URL)

      expect(fetch).toHaveBeenCalledWith(`${BASE_URL}/api/v1/accounts/acct-1/folders`, {})
      expect(result).toEqual({ folders, specialFolders })
    })
  })

  describe('createFolder', () => {
    it('POSTs { parent, name } to the folders URL and returns the created Folder on 201', async () => {
      const created: Folder = {
        name: 'Receipts',
        delimiter: '/',
        attributes: [],
        uidValidity: 123,
        exists: 0,
        unseen: 0,
        uidNext: 1,
      }
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(201, created))

      const result = await createFolder('acct-1', '', 'Receipts', BASE_URL)

      expect(fetch).toHaveBeenCalledWith(`${BASE_URL}/api/v1/accounts/acct-1/folders`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ parent: '', name: 'Receipts' }),
      })
      expect(result).toEqual(created)
    })

    it('sends a non-empty parent for a nested folder', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(
        jsonResponse(201, { name: 'Receipts/2026', delimiter: '/', attributes: [], uidValidity: 1, exists: 0, unseen: 0, uidNext: 1 }),
      )

      await createFolder('acct-1', 'Receipts', '2026', BASE_URL)

      expect(fetch).toHaveBeenCalledWith(
        `${BASE_URL}/api/v1/accounts/acct-1/folders`,
        expect.objectContaining({ body: JSON.stringify({ parent: 'Receipts', name: '2026' }) }),
      )
    })

    it('throws ApiError with code conflict when the server rejects the name', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(
        jsonResponse(409, { error: 'conflict', message: 'a folder named Receipts already exists' }),
      )

      await expect(createFolder('acct-1', '', 'Receipts', BASE_URL)).rejects.toMatchObject({
        status: 409,
        code: 'conflict',
        message: 'a folder named Receipts already exists',
      })
    })

    it('throws ApiError with code bad_request for an empty/oversized name', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(400, { error: 'bad_request', message: 'name is required' }))

      await expect(createFolder('acct-1', '', '', BASE_URL)).rejects.toMatchObject({
        status: 400,
        code: 'bad_request',
      })
    })
  })

  describe('renameFolder', () => {
    it('PATCHes { newName } to the percent-encoded folder URL and resolves on 204', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(new Response(null, { status: 204 }))

      await expect(renameFolder('acct-1', 'Sub Folder', 'Renamed', BASE_URL)).resolves.toBeUndefined()

      expect(fetch).toHaveBeenCalledWith(`${BASE_URL}/api/v1/accounts/acct-1/folders/Sub%20Folder`, {
        method: 'PATCH',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ newName: 'Renamed' }),
      })
    })

    it('throws ApiError with code protected_folder for a system/special-use folder', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(
        jsonResponse(409, { error: 'protected_folder', message: 'INBOX cannot be renamed' }),
      )

      await expect(renameFolder('acct-1', 'INBOX', 'My Inbox', BASE_URL)).rejects.toMatchObject({
        status: 409,
        code: 'protected_folder',
        message: 'INBOX cannot be renamed',
      })
    })

    it('throws ApiError with code conflict when the server rejects the new name', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(
        jsonResponse(409, { error: 'conflict', message: 'a folder named Renamed already exists' }),
      )

      await expect(renameFolder('acct-1', 'Receipts', 'Renamed', BASE_URL)).rejects.toMatchObject({
        status: 409,
        code: 'conflict',
      })
    })
  })

  describe('deleteFolder', () => {
    it('DELETEs the percent-encoded folder URL and resolves on 204', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(new Response(null, { status: 204 }))

      await expect(deleteFolder('acct-1', 'Sub Folder', BASE_URL)).resolves.toBeUndefined()

      expect(fetch).toHaveBeenCalledWith(`${BASE_URL}/api/v1/accounts/acct-1/folders/Sub%20Folder`, {
        method: 'DELETE',
      })
    })

    it('throws ApiError with code protected_folder for a system/special-use folder', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(
        jsonResponse(409, { error: 'protected_folder', message: 'Trash cannot be deleted' }),
      )

      await expect(deleteFolder('acct-1', 'Trash', BASE_URL)).rejects.toMatchObject({
        status: 409,
        code: 'protected_folder',
        message: 'Trash cannot be deleted',
      })
    })
  })

  describe('subscribeFolder', () => {
    it('POSTs to the percent-encoded folder/subscribe URL and resolves on 204', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(new Response(null, { status: 204 }))

      await expect(subscribeFolder('acct-1', 'Sub Folder', BASE_URL)).resolves.toBeUndefined()

      expect(fetch).toHaveBeenCalledWith(`${BASE_URL}/api/v1/accounts/acct-1/folders/Sub%20Folder/subscribe`, {
        method: 'POST',
      })
    })
  })

  describe('unsubscribeFolder', () => {
    it('POSTs to the percent-encoded folder/unsubscribe URL and resolves on 204', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(new Response(null, { status: 204 }))

      await expect(unsubscribeFolder('acct-1', 'Sub Folder', BASE_URL)).resolves.toBeUndefined()

      expect(fetch).toHaveBeenCalledWith(`${BASE_URL}/api/v1/accounts/acct-1/folders/Sub%20Folder/unsubscribe`, {
        method: 'POST',
      })
    })

    it('throws a distinguishable ApiError when the folder does not exist', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(404, { error: 'not_found', message: 'no such folder' }))

      await expect(unsubscribeFolder('acct-1', 'Missing', BASE_URL)).rejects.toMatchObject({
        status: 404,
        code: 'not_found',
      })
    })
  })

  describe('setMessageFlags', () => {
    it('sends a PATCH with the add/remove flag arrays to the percent-encoded folder URL', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(new Response(null, { status: 204 }))

      await setMessageFlags('acct-1', 'Sub Folder', 991, ['\\Seen'], [], undefined, BASE_URL)

      expect(fetch).toHaveBeenCalledWith(
        `${BASE_URL}/api/v1/accounts/acct-1/folders/Sub%20Folder/messages/991/flags`,
        {
          method: 'PATCH',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ add: ['\\Seen'], remove: [] }),
        },
      )
    })

    it('throws a distinguishable ApiError for not_found', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(404, { error: 'not_found', message: 'gone' }))

      await expect(setMessageFlags('acct-1', 'INBOX', 991, [], ['\\Seen'], undefined, BASE_URL)).rejects.toMatchObject({
        status: 404,
        code: 'not_found',
      })
    })
  })

  describe('moveMessage', () => {
    it('sends a POST with destFolder to the percent-encoded folder/uid URL and returns newUid', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(
        new Response(JSON.stringify({ newUid: 1042 }), { status: 200 }),
      )

      const result = await moveMessage('acct-1', 'INBOX', 991, 'Trash', undefined, BASE_URL)

      expect(fetch).toHaveBeenCalledWith(`${BASE_URL}/api/v1/accounts/acct-1/folders/INBOX/messages/991/move`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ destFolder: 'Trash' }),
      })
      expect(result).toEqual({ newUid: 1042 })
    })

    it('returns a null newUid when the server does not support UIDPLUS', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(new Response(JSON.stringify({ newUid: null }), { status: 200 }))

      const result = await moveMessage('acct-1', 'INBOX', 991, 'Trash', undefined, BASE_URL)

      expect(result).toEqual({ newUid: null })
    })

    it('throws a distinguishable ApiError for imap_unavailable', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(502, { error: 'imap_unavailable', message: 'down' }))

      await expect(moveMessage('acct-1', 'INBOX', 991, 'Trash', undefined, BASE_URL)).rejects.toMatchObject({
        status: 502,
        code: 'imap_unavailable',
      })
    })
  })

  describe('copyMessage', () => {
    it('sends a POST with destFolder to the percent-encoded folder/uid copy URL and returns newUid', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(new Response(JSON.stringify({ newUid: 17 }), { status: 200 }))

      const result = await copyMessage('acct-1', 'INBOX', 991, 'Receipts', undefined, BASE_URL)

      expect(fetch).toHaveBeenCalledWith(`${BASE_URL}/api/v1/accounts/acct-1/folders/INBOX/messages/991/copy`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ destFolder: 'Receipts' }),
      })
      expect(result).toEqual({ newUid: 17 })
    })

    it('returns a null newUid when the server does not support UIDPLUS', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(new Response(JSON.stringify({ newUid: null }), { status: 200 }))

      const result = await copyMessage('acct-1', 'INBOX', 991, 'Receipts', undefined, BASE_URL)

      expect(result).toEqual({ newUid: null })
    })

    it('percent-encodes the folder name in the request URL', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(new Response(JSON.stringify({ newUid: 1 }), { status: 200 }))

      await copyMessage('acct-1', 'Sub Folder', 7, 'Receipts', undefined, BASE_URL)

      expect(fetch).toHaveBeenCalledWith(expect.stringContaining('Sub%20Folder'), expect.anything())
    })

    it('throws a distinguishable ApiError for imap_unavailable', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(502, { error: 'imap_unavailable', message: 'down' }))

      await expect(copyMessage('acct-1', 'INBOX', 991, 'Receipts', undefined, BASE_URL)).rejects.toMatchObject({
        status: 502,
        code: 'imap_unavailable',
      })
    })
  })

  describe('permanentlyDeleteMessage', () => {
    it('sends a POST with no body to the trash permanent-delete URL', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(new Response(null, { status: 204 }))

      await permanentlyDeleteMessage('acct-1', 42, undefined, BASE_URL)

      expect(fetch).toHaveBeenCalledWith(`${BASE_URL}/api/v1/accounts/acct-1/trash/messages/42/permanent-delete`, {
        method: 'POST',
      })
    })

    it('throws a distinguishable ApiError for unsupported_extension when Trash cannot be resolved', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(
        jsonResponse(404, { error: 'unsupported_extension', message: 'no trash' }),
      )

      await expect(permanentlyDeleteMessage('acct-1', 42, undefined, BASE_URL)).rejects.toMatchObject({
        status: 404,
        code: 'unsupported_extension',
      })
    })
  })

  // specs/012 contracts/message-identity.md: actions carry the folder's uidValidity.
  describe('uidValidity on message actions', () => {
    function sentBody(): unknown {
      const init = vi.mocked(fetch).mock.calls[0][1]
      return init?.body === undefined ? undefined : JSON.parse(init.body as string)
    }

    it('setMessageFlags sends uidValidity next to add/remove', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(new Response(null, { status: 204 }))
      await setMessageFlags('acct-1', 'INBOX', 991, ['\\Seen'], [], 7, BASE_URL)
      expect(sentBody()).toEqual({ add: ['\\Seen'], remove: [], uidValidity: 7 })
    })

    it('setMessageFlags omits uidValidity when not given', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(new Response(null, { status: 204 }))
      await setMessageFlags('acct-1', 'INBOX', 991, ['\\Seen'], [], undefined, BASE_URL)
      expect(vi.mocked(fetch).mock.calls[0][1]?.body).toBe(JSON.stringify({ add: ['\\Seen'], remove: [] }))
    })

    it('moveMessage sends uidValidity and returns the destination uidValidity', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(200, { newUid: 1042, uidValidity: 9 }))
      const result = await moveMessage('acct-1', 'INBOX', 991, 'Trash', 7, BASE_URL)
      expect(sentBody()).toEqual({ destFolder: 'Trash', uidValidity: 7 })
      expect(result).toEqual({ newUid: 1042, uidValidity: 9 })
    })

    it('moveMessage omits uidValidity when not given', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(200, { newUid: null }))
      await moveMessage('acct-1', 'INBOX', 991, 'Trash', undefined, BASE_URL)
      expect(vi.mocked(fetch).mock.calls[0][1]?.body).toBe(JSON.stringify({ destFolder: 'Trash' }))
    })

    it('copyMessage sends uidValidity and returns the destination uidValidity', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(200, { newUid: 17, uidValidity: 3 }))
      const result = await copyMessage('acct-1', 'INBOX', 991, 'Receipts', 7, BASE_URL)
      expect(sentBody()).toEqual({ destFolder: 'Receipts', uidValidity: 7 })
      expect(result).toEqual({ newUid: 17, uidValidity: 3 })
    })

    it('permanentlyDeleteMessage sends {uidValidity} as a JSON body', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(new Response(null, { status: 204 }))
      await permanentlyDeleteMessage('acct-1', 42, 7, BASE_URL)
      expect(fetch).toHaveBeenCalledWith(`${BASE_URL}/api/v1/accounts/acct-1/trash/messages/42/permanent-delete`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ uidValidity: 7 }),
      })
    })

    it('bulkMessageAction sends uidValidity per target and omits it where not given', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(200, { results: [] }))
      await bulkMessageAction(
        'acct-1',
        {
          action: 'move',
          targets: [
            { folder: 'INBOX', uid: 101, uidValidity: 7 },
            { folder: 'Receipts', uid: 55 },
          ],
          destFolder: 'Archive',
        },
        BASE_URL,
      )
      expect(sentBody()).toEqual({
        action: 'move',
        targets: [{ folder: 'INBOX', uid: 101, uidValidity: 7 }, { folder: 'Receipts', uid: 55 }],
        destFolder: 'Archive',
      })
      expect(vi.mocked(fetch).mock.calls[0][1]?.body).not.toContain('"uid":55,"uidValidity"')
    })

    it('a stale uidValidity is a distinguishable 409 uid_validity_changed', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(
        jsonResponse(409, { error: 'uid_validity_changed', message: 'folder changed; reload' }),
      )
      await expect(setMessageFlags('acct-1', 'INBOX', 991, ['\\Seen'], [], 7, BASE_URL)).rejects.toMatchObject({
        status: 409,
        code: 'uid_validity_changed',
      })
    })

    it('searchMessages returns each result with its uidValidity', async () => {
      const results = [{ folder: 'Archive', uidValidity: 4, message: { uid: 1 } }]
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(200, { results }))
      const response = await searchMessages('acct-1', { q: 'x', scope: 'all_folders' }, BASE_URL)
      expect(response.results[0].uidValidity).toBe(4)
    })
  })

  describe('listMessages', () => {
    const messages: MessageSummary[] = [
      {
        uid: 991,
        envelope: {
          from: [{ name: '', mailbox: 'a', host: 'example.com', email: 'a@example.com' }],
          to: [{ name: '', mailbox: 'b', host: 'example.com', email: 'b@example.com' }],
          subject: 'Hi',
          date: '2026-07-24T10:00:00Z',
        },
        flags: ['\\Seen'],
        size: 4096,
        snippet: '',
        hasAttachments: false,
      },
    ]

    it('includes limit and before query params when provided', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(200, { messages, uidValidity: 7 }))

      const result = await listMessages('acct-1', 'INBOX', { limit: 25, before: 100 }, BASE_URL)

      expect(fetch).toHaveBeenCalledWith(
        `${BASE_URL}/api/v1/accounts/acct-1/folders/INBOX/messages?limit=25&before=100`,
        {},
      )
      expect(result).toEqual({ messages, uidValidity: 7 })
    })

    it('omits limit and before query params when not provided', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(200, { messages, uidValidity: 7 }))

      const result = await listMessages('acct-1', 'INBOX', {}, BASE_URL)

      expect(fetch).toHaveBeenCalledWith(`${BASE_URL}/api/v1/accounts/acct-1/folders/INBOX/messages`, {})
      expect(result).toEqual({ messages, uidValidity: 7 })
    })

    it('percent-encodes the folder name', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(200, { messages }))

      await listMessages('acct-1', 'Sent Items', {}, BASE_URL)

      expect(fetch).toHaveBeenCalledWith(
        `${BASE_URL}/api/v1/accounts/acct-1/folders/Sent%20Items/messages`,
        {},
      )
    })

    it('asks for deferred previews when deferPreviews is set', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(200, { messages }))

      await listMessages('acct-1', 'INBOX', { limit: 50, deferPreviews: true }, BASE_URL)

      expect(fetch).toHaveBeenCalledWith(
        `${BASE_URL}/api/v1/accounts/acct-1/folders/INBOX/messages?limit=50&previews=deferred`,
        {},
      )
    })
  })

  describe('listMessagesByUid', () => {
    it('asks for the UIDs as a comma list in an encoded folder and returns uidValidity', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(200, { messages: [], uidValidity: 9 }))

      const result = await listMessagesByUid('acct-1', 'Sent Items/2026', [12, 7, 3], {}, BASE_URL)

      expect(fetch).toHaveBeenCalledWith(
        `${BASE_URL}/api/v1/accounts/acct-1/folders/Sent%20Items%2F2026/messages?uids=12,7,3`,
        {},
      )
      expect(result).toEqual({ messages: [], uidValidity: 9 })
    })

    it('asks for deferred previews when deferPreviews is set', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(200, { messages: [], uidValidity: 9 }))

      await listMessagesByUid('acct-1', 'INBOX', [5], { deferPreviews: true }, BASE_URL)

      expect(fetch).toHaveBeenCalledWith(
        `${BASE_URL}/api/v1/accounts/acct-1/folders/INBOX/messages?uids=5&previews=deferred`,
        {},
      )
    })

    it('passes the abort signal', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(200, { messages: [], uidValidity: 9 }))
      const controller = new AbortController()

      await listMessagesByUid('acct-1', 'INBOX', [5], {}, BASE_URL, controller.signal)

      expect(fetch).toHaveBeenCalledWith(expect.any(String), { signal: controller.signal })
    })

    it('rejects 0 or more than 100 UIDs without a request', async () => {
      const many = Array.from({ length: 101 }, (_, i) => i + 1)
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(200, { messages: [], uidValidity: 9 }))

      await expect(listMessagesByUid('acct-1', 'INBOX', [], {}, BASE_URL)).rejects.toThrow(Error)
      await expect(listMessagesByUid('acct-1', 'INBOX', many, {}, BASE_URL)).rejects.toThrow(Error)
      await expect(listMessagesByUid('acct-1', 'INBOX', many.slice(0, 100), {}, BASE_URL)).resolves.toBeDefined()
      expect(fetch).toHaveBeenCalledTimes(1)
    })
  })

  describe('fetchPreviews', () => {
    it('POSTs the UIDs and returns the previews keyed by number', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(200, { previews: { '3': 'three', '5': 'five' } }))

      const result = await fetchPreviews('acct-1', 'Sent Items', [3, 4, 5], BASE_URL)

      expect(fetch).toHaveBeenCalledWith(`${BASE_URL}/api/v1/accounts/acct-1/folders/Sent%20Items/previews`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ uids: [3, 4, 5] }),
      })
      expect(result).toEqual({ 3: 'three', 5: 'five' })
    })

    it('throws ApiError on an error response', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(400, { error: 'bad_request', message: 'uids' }))

      await expect(fetchPreviews('acct-1', 'INBOX', [], BASE_URL)).rejects.toMatchObject({
        status: 400,
        code: 'bad_request',
      })
    })
  })

  describe('searchMessages', () => {
    const results: SearchResult[] = [
      {
        folder: 'INBOX',
        uidValidity: 7,
        message: {
          uid: 42,
          envelope: {
            from: [{ name: '', mailbox: 'a', host: 'example.com', email: 'a@example.com' }],
            to: [{ name: '', mailbox: 'b', host: 'example.com', email: 'b@example.com' }],
            subject: 'Invoice',
            date: '2026-07-01T10:00:00Z',
          },
          flags: ['\\Seen'],
          size: 4096,
          snippet: '',
          hasAttachments: false,
        },
      },
    ]

    it('always sends q, and includes scope/folder/limit/before only when provided', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(200, { results }))

      const result = await searchMessages(
        'acct-1',
        { q: 'invoice', scope: 'all_folders', folder: 'INBOX', limit: 25, before: 100 },
        BASE_URL,
      )

      expect(fetch).toHaveBeenCalledWith(
        `${BASE_URL}/api/v1/accounts/acct-1/search?q=invoice&scope=all_folders&folder=INBOX&limit=25&before=100`,
        {},
      )
      expect(result).toEqual({ results })
    })

    it('omits scope/folder/limit/before from the query string when not provided', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(200, { results: [] }))

      const result = await searchMessages('acct-1', { q: 'invoice' }, BASE_URL)

      expect(fetch).toHaveBeenCalledWith(`${BASE_URL}/api/v1/accounts/acct-1/search?q=invoice`, {})
      expect(result).toEqual({ results: [] })
    })

    it('percent-encodes q and folder', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(200, { results: [] }))

      await searchMessages('acct-1', { q: 'a b', folder: 'Sub Folder' }, BASE_URL)

      expect(fetch).toHaveBeenCalledWith(
        `${BASE_URL}/api/v1/accounts/acct-1/search?q=a+b&folder=Sub+Folder`,
        {},
      )
    })

    it('sends each filter as its contract parameter, and no q when there are no words', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(200, { results: [] }))

      await searchMessages(
        'acct-1',
        {
          q: '',
          scope: 'folder',
          filters: {
            unread: true,
            flagged: true,
            attachments: true,
            from: 'alice',
            to: 'bob@example.com',
            since: '2026-11-20',
            until: '2026-11-27',
            largerMb: 5,
          },
        },
        BASE_URL,
      )

      expect(fetch).toHaveBeenCalledWith(
        `${BASE_URL}/api/v1/accounts/acct-1/search?unread=1&flagged=1&attachments=1&from=alice&to=bob%40example.com&since=2026-11-20&until=2026-11-27&larger=5&scope=folder`,
        {},
      )
    })

    it('sends only the filters that are on', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(200, { results: [] }))

      await searchMessages('acct-1', { q: 'invoice', filters: { unread: false, from: '', largerMb: 0, flagged: true } }, BASE_URL)

      expect(fetch).toHaveBeenCalledWith(`${BASE_URL}/api/v1/accounts/acct-1/search?q=invoice&flagged=1`, {})
    })

    it('passes skipped through', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(200, { results, skipped: ['attachments'] }))

      const result = await searchMessages('acct-1', { q: '', filters: { attachments: true } }, BASE_URL)

      expect(result).toEqual({ results, skipped: ['attachments'] })
    })

    it('resolves with an empty results array on a 200 with no matches', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(200, { results: [] }))

      const result = await searchMessages('acct-1', { q: 'nomatch' }, BASE_URL)

      expect(result).toEqual({ results: [] })
    })

    it('throws a distinguishable ApiError for imap_unavailable', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(502, { error: 'imap_unavailable', message: 'down' }))

      await expect(searchMessages('acct-1', { q: 'invoice' }, BASE_URL)).rejects.toMatchObject({
        status: 502,
        code: 'imap_unavailable',
      })
    })

    it('throws a distinguishable ApiError for reauth_required', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(
        jsonResponse(409, { error: 'reauth_required', message: 'expired' }),
      )

      await expect(searchMessages('acct-1', { q: 'invoice' }, BASE_URL)).rejects.toMatchObject({
        status: 409,
        code: 'reauth_required',
      })
    })

    it('throws a distinguishable ApiError for unsupported_extension', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(
        jsonResponse(404, { error: 'unsupported_extension', message: 'no SEARCH' }),
      )

      await expect(searchMessages('acct-1', { q: 'invoice' }, BASE_URL)).rejects.toMatchObject({
        status: 404,
        code: 'unsupported_extension',
      })
    })
  })

  describe('bulkMessageAction', () => {
    it('exports BULK_ACTION_MAX_TARGETS matching the backend cap (specs/005 FR-018)', () => {
      expect(BULK_ACTION_MAX_TARGETS).toBe(500)
    })

    it('sends a set_flags bulk request as-is and returns per-target results', async () => {
      const results: BulkActionResultItem[] = [
        { folder: 'INBOX', uid: 101, error: null },
        { folder: 'Receipts', uid: 55, error: null },
      ]
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(200, { results }))

      const request: BulkActionRequest = {
        action: 'set_flags',
        targets: [
          { folder: 'INBOX', uid: 101 },
          { folder: 'Receipts', uid: 55 },
        ],
        add: ['\\Seen'],
        remove: [],
      }
      const result = await bulkMessageAction('acct-1', request, BASE_URL)

      expect(fetch).toHaveBeenCalledWith(`${BASE_URL}/api/v1/accounts/acct-1/messages/bulk`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(request),
      })
      expect(result).toEqual({ results })
    })

    it('sends a move bulk request and returns results carrying newUid', async () => {
      const results: BulkActionResultItem[] = [{ folder: 'INBOX', uid: 101, error: null, newUid: 900 }]
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(200, { results }))

      const request: BulkActionRequest = {
        action: 'move',
        targets: [{ folder: 'INBOX', uid: 101 }],
        destFolder: 'Archive',
      }
      const result = await bulkMessageAction('acct-1', request, BASE_URL)

      expect(fetch).toHaveBeenCalledWith(
        `${BASE_URL}/api/v1/accounts/acct-1/messages/bulk`,
        expect.objectContaining({ body: JSON.stringify(request) }),
      )
      expect(result).toEqual({ results })
    })

    it('sends a delete bulk request with no extra fields beyond action/targets', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(
        jsonResponse(200, {
          results: [
            { folder: 'INBOX', uid: 101, error: null },
            { folder: 'INBOX', uid: 102, error: null },
          ],
        }),
      )

      const request: BulkActionRequest = {
        action: 'delete',
        targets: [
          { folder: 'INBOX', uid: 101 },
          { folder: 'INBOX', uid: 102 },
        ],
      }
      await bulkMessageAction('acct-1', request, BASE_URL)

      expect(fetch).toHaveBeenCalledWith(
        `${BASE_URL}/api/v1/accounts/acct-1/messages/bulk`,
        expect.objectContaining({ body: JSON.stringify(request) }),
      )
    })

    it('resolves with a 200 even when every target failed, surfacing each error individually', async () => {
      const results: BulkActionResultItem[] = [
        { folder: 'INBOX', uid: 101, error: 'not_found: message no longer exists' },
        { folder: 'Receipts', uid: 55, error: 'imap_unavailable: connection reset' },
      ]
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(200, { results }))

      const result = await bulkMessageAction(
        'acct-1',
        { action: 'delete', targets: [{ folder: 'INBOX', uid: 101 }, { folder: 'Receipts', uid: 55 }] },
        BASE_URL,
      )

      expect(result.results.every((r) => r.error !== null)).toBe(true)
      expect(result).toEqual({ results })
    })

    it('resolves with a mixed success/failure results array on a 200', async () => {
      const results: BulkActionResultItem[] = [
        { folder: 'INBOX', uid: 101, error: null },
        { folder: 'INBOX', uid: 102, error: 'not_found: message no longer exists' },
      ]
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(200, { results }))

      const result = await bulkMessageAction(
        'acct-1',
        { action: 'delete', targets: [{ folder: 'INBOX', uid: 101 }, { folder: 'INBOX', uid: 102 }] },
        BASE_URL,
      )

      expect(result.results.filter((r) => r.error === null)).toHaveLength(1)
      expect(result.results.filter((r) => r.error !== null)).toHaveLength(1)
    })

    it('throws a distinguishable ApiError for batch_too_large (defense-in-depth 400)', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(
        jsonResponse(400, { error: 'batch_too_large', message: 'at most 500 targets per request' }),
      )

      await expect(
        bulkMessageAction('acct-1', { action: 'delete', targets: [{ folder: 'INBOX', uid: 1 }] }, BASE_URL),
      ).rejects.toMatchObject({ status: 400, code: 'batch_too_large' })
    })

    it('throws a distinguishable ApiError for imap_unavailable', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(502, { error: 'imap_unavailable', message: 'down' }))

      await expect(
        bulkMessageAction('acct-1', { action: 'delete', targets: [{ folder: 'INBOX', uid: 1 }] }, BASE_URL),
      ).rejects.toMatchObject({ status: 502, code: 'imap_unavailable' })
    })
  })

  describe('fetchBodyPartUrl', () => {
    it('builds the correct URL for a normal partPath', () => {
      const url = fetchBodyPartUrl('acct-1', 'INBOX', 991, '1.2', BASE_URL)
      expect(url).toBe(`${BASE_URL}/api/v1/accounts/acct-1/folders/INBOX/messages/991/parts/1.2`)
    })

    it('defaults an empty partPath to "-"', () => {
      const url = fetchBodyPartUrl('acct-1', 'INBOX', 991, '', BASE_URL)
      expect(url).toBe(`${BASE_URL}/api/v1/accounts/acct-1/folders/INBOX/messages/991/parts/-`)
    })

    it('percent-encodes a folder name containing a slash', () => {
      const url = fetchBodyPartUrl('acct-1', 'Archive/2026', 991, '-', BASE_URL)
      expect(url).toBe(
        `${BASE_URL}/api/v1/accounts/acct-1/folders/Archive%2F2026/messages/991/parts/-`,
      )
    })
  })

  describe('error handling', () => {
    it.each([
      ['imap_unavailable', 502],
      ['reauth_required', 409],
      ['unsupported_extension', 404],
      ['not_found', 404],
    ] as const)('maps %s (%d) to a typed ApiError', async (code, status) => {
      vi.mocked(fetch).mockImplementation(async () =>
        jsonResponse(status, { error: code, message: `details for ${code}` }),
      )

      let caught: unknown
      try {
        await listFolders('acct-1', BASE_URL)
      } catch (err) {
        caught = err
      }

      expect(caught).toBeInstanceOf(ApiError)
      expect(caught).toMatchObject({ status, code })
    })

    it('falls back to a generic ApiError with code undefined for a non-JSON 5xx body', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(
        new Response('Internal Server Error', { status: 500 }),
      )

      await expect(listFolders('acct-1', BASE_URL)).rejects.toMatchObject({
        status: 500,
        code: undefined,
      })
    })
  })

  describe('sendMessage', () => {
    // "hello" as bytes, for round-trip verification below.
    const attachmentBytes = new TextEncoder().encode('hello attachment bytes')
    const attachmentBlob = new Blob([attachmentBytes], { type: 'text/plain' })

    function fullAcceptResponse(): SendMessageResponse {
      return {
        accepted: ['them@example.com'],
        rejected: {},
        messageId: '<abc@imapio>',
        sentCopy: 'saved',
        draftRemoved: null,
      }
    }

    function partialRejectResponse(): SendMessageResponse {
      return {
        accepted: ['good@example.com'],
        rejected: { 'bad@example.com': '550 no such user' },
        messageId: '<def@imapio>',
        sentCopy: 'saved',
        draftRemoved: null,
      }
    }

    it('POSTs the correctly-shaped request body, base64-encoding attachment content', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(200, fullAcceptResponse()))

      await sendMessage(
        'acct-1',
        {
          from: 'me@example.com',
          to: ['them@example.com'],
          cc: [],
          bcc: [],
          subject: 'Hi',
          textBody: 'Hello!',
          htmlBody: null,
          attachments: [{ filename: 'notes.txt', mimeType: 'text/plain', content: attachmentBlob }],
        },
        BASE_URL,
      )

      expect(fetch).toHaveBeenCalledTimes(1)
      const [url, init] = vi.mocked(fetch).mock.calls[0]
      expect(url).toBe(`${BASE_URL}/api/v1/accounts/acct-1/messages`)
      expect(init).toMatchObject({ method: 'POST', headers: { 'Content-Type': 'application/json' } })

      const parsedBody = JSON.parse(init?.body as string) as {
        from: string
        to: string[]
        cc: string[]
        bcc: string[]
        subject: string
        textBody: string
        htmlBody: string | null
        attachments: { filename: string; mimeType: string; contentBase64: string }[]
      }

      expect(parsedBody).toMatchObject({
        from: 'me@example.com',
        to: ['them@example.com'],
        cc: [],
        bcc: [],
        subject: 'Hi',
        textBody: 'Hello!',
        htmlBody: null,
      })
      expect(parsedBody.attachments).toHaveLength(1)
      expect(parsedBody.attachments[0]).toMatchObject({
        filename: 'notes.txt',
        mimeType: 'text/plain',
      })

      // Round-trip: decode the base64 the wrapper produced and compare to the original bytes.
      const decodedBinary = atob(parsedBody.attachments[0].contentBase64)
      const decodedBytes = Array.from(decodedBinary, (char) => char.charCodeAt(0))
      expect(decodedBytes).toEqual(Array.from(attachmentBytes))
    })

    it('sends the reply/forward fields of specs/018; a draft of the same leaves out origin', async () => {
      const ref = { folder: 'INBOX', uid: 42, uidValidity: 7 }
      const message = {
        from: 'alice@example.com',
        to: ['bob@example.net'],
        subject: 'Fwd: Lunch',
        inReplyTo: '<a@example.net>',
        references: ['<r1@example.net>', '<a@example.net>'],
        origin: { ...ref, action: 'forward' as const },
        attachOriginal: ref,
      }
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(200, { ...fullAcceptResponse(), originMarked: true }))
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(201, { uid: 3, folder: 'Drafts' }))

      const sent = await sendMessage('acct-1', message, BASE_URL)
      await saveDraft('acct-1', message, BASE_URL)

      expect(sent.originMarked).toBe(true)
      const [sendBody, draftBody] = vi
        .mocked(fetch)
        .mock.calls.map(([, init]) => JSON.parse(init?.body as string) as Record<string, unknown>)
      expect(sendBody).toMatchObject({
        inReplyTo: '<a@example.net>',
        references: ['<r1@example.net>', '<a@example.net>'],
        origin: { folder: 'INBOX', uid: 42, uidValidity: 7, action: 'forward' },
        attachOriginal: ref,
      })
      expect(draftBody).toMatchObject({
        inReplyTo: '<a@example.net>',
        references: ['<r1@example.net>', '<a@example.net>'],
        attachOriginal: ref,
      })
      expect(draftBody).not.toHaveProperty('origin')
    })

    it('resolves (not throws) on a 200 full-accept response', async () => {
      const response = fullAcceptResponse()
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(200, response))

      const result = await sendMessage('acct-1', { from: 'me@example.com', subject: 'Hi' }, BASE_URL)

      expect(result).toEqual(response)
    })

    it('resolves (not throws) on a 200 partial-rejection response', async () => {
      const response = partialRejectResponse()
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(200, response))

      const result = await sendMessage('acct-1', { from: 'me@example.com', subject: 'Hi' }, BASE_URL)

      expect(result).toEqual(response)
      expect(result.rejected).toEqual({ 'bad@example.com': '550 no such user' })
    })

    it.each([
      ['imap_unavailable', 502],
      ['reauth_required', 409],
      ['send_rejected', 422],
      ['invalid_request', 400],
    ] as const)('maps %s (%d) to a typed ApiError', async (code, status) => {
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(status, { error: code, message: `details for ${code}` }))

      let caught: unknown
      try {
        await sendMessage('acct-1', { from: 'me@example.com', subject: 'Hi' }, BASE_URL)
      } catch (err) {
        caught = err
      }

      expect(caught).toBeInstanceOf(ApiError)
      expect(caught).toMatchObject({ status, code })
    })
  })

  describe('sieve wrappers', () => {
    describe('listScripts', () => {
      it('builds the correct URL and parses scripts from a 200 response', async () => {
        const scripts: ScriptSummary[] = [
          { name: 'my-filters', active: true },
          { name: 'draft', active: false },
        ]
        vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(200, { scripts }))

        const result = await listScripts('acct-1', BASE_URL)

        expect(fetch).toHaveBeenCalledWith(`${BASE_URL}/api/v1/accounts/acct-1/sieve/scripts`, {})
        expect(result).toEqual(scripts)
      })

      it('passes the abort signal to fetch', async () => {
        vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(200, { scripts: [] }))
        const controller = new AbortController()

        await listScripts('acct-1', BASE_URL, controller.signal)

        expect(fetch).toHaveBeenCalledWith(`${BASE_URL}/api/v1/accounts/acct-1/sieve/scripts`, {
          signal: controller.signal,
        })
      })
    })

    describe('getScript', () => {
      it('builds the correct URL and parses a script from a 200 response', async () => {
        const script: SieveScript = {
          name: 'my-filters',
          content: 'require ["fileinto"];\n',
          active: true,
        }
        vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(200, script))

        const result = await getScript('acct-1', 'my-filters', BASE_URL)

        expect(fetch).toHaveBeenCalledWith(`${BASE_URL}/api/v1/accounts/acct-1/sieve/scripts/my-filters`, {})
        expect(result).toEqual(script)
      })

      it('percent-encodes the script name', async () => {
        const script: SieveScript = { name: 'my filters', content: '', active: false }
        vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(200, script))

        await getScript('acct-1', 'my filters', BASE_URL)

        expect(fetch).toHaveBeenCalledWith(`${BASE_URL}/api/v1/accounts/acct-1/sieve/scripts/my%20filters`, {})
      })

      it('throws ApiError with code not_found on a 404 not_found body', async () => {
        vi.mocked(fetch).mockResolvedValueOnce(
          jsonResponse(404, { error: 'not_found', message: 'no such script' }),
        )

        await expect(getScript('acct-1', 'missing', BASE_URL)).rejects.toMatchObject({
          status: 404,
          code: 'not_found',
        })
      })
    })

    describe('putScript', () => {
      it('PUTs the raw script text with Content-Type: application/sieve, not JSON', async () => {
        vi.mocked(fetch).mockResolvedValueOnce(new Response(null, { status: 204 }))

        const content = 'require ["fileinto"];\nif header :contains "subject" "spam" {\n  fileinto "Junk";\n}\n'
        await putScript('acct-1', 'my-filters', content, BASE_URL)

        expect(fetch).toHaveBeenCalledTimes(1)
        const [url, init] = vi.mocked(fetch).mock.calls[0]
        expect(url).toBe(`${BASE_URL}/api/v1/accounts/acct-1/sieve/scripts/my-filters`)
        expect(init).toMatchObject({
          method: 'PUT',
          headers: { 'Content-Type': 'application/sieve' },
          body: content,
        })
      })

      it('resolves (no return value) on a 204 response', async () => {
        vi.mocked(fetch).mockResolvedValueOnce(new Response(null, { status: 204 }))

        await expect(putScript('acct-1', 'my-filters', 'require [];', BASE_URL)).resolves.toBeUndefined()
      })

      it('throws ApiError with code script_rejected on a 422 response', async () => {
        vi.mocked(fetch).mockResolvedValueOnce(
          jsonResponse(422, { error: 'script_rejected', message: 'line 3: syntax error' }),
        )

        await expect(putScript('acct-1', 'my-filters', 'bogus', BASE_URL)).rejects.toMatchObject({
          status: 422,
          code: 'script_rejected',
        })
      })

      it.each([
        ['imap_unavailable', 502],
        ['reauth_required', 409],
        ['unsupported_extension', 404],
        ['sieve_not_configured', 404],
      ] as const)('maps %s (%d) to a typed ApiError', async (code, status) => {
        vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(status, { error: code, message: `details for ${code}` }))

        await expect(putScript('acct-1', 'my-filters', 'require [];', BASE_URL)).rejects.toMatchObject({
          status,
          code,
        })
      })
    })

    describe('deleteScript', () => {
      it('DELETEs the correct URL', async () => {
        vi.mocked(fetch).mockResolvedValueOnce(new Response(null, { status: 204 }))

        await deleteScript('acct-1', 'my-filters', BASE_URL)

        expect(fetch).toHaveBeenCalledWith(
          `${BASE_URL}/api/v1/accounts/acct-1/sieve/scripts/my-filters`,
          { method: 'DELETE' },
        )
      })

      it('throws ApiError with code script_rejected when deleting the active script', async () => {
        vi.mocked(fetch).mockResolvedValueOnce(
          jsonResponse(422, { error: 'script_rejected', message: 'cannot delete active script' }),
        )

        await expect(deleteScript('acct-1', 'my-filters', BASE_URL)).rejects.toMatchObject({
          status: 422,
          code: 'script_rejected',
        })
      })
    })

    describe('activateScript', () => {
      it('POSTs to the correct activate URL for a named script', async () => {
        vi.mocked(fetch).mockResolvedValueOnce(new Response(null, { status: 204 }))

        await activateScript('acct-1', 'my-filters', BASE_URL)

        expect(fetch).toHaveBeenCalledWith(
          `${BASE_URL}/api/v1/accounts/acct-1/sieve/scripts/my-filters/activate`,
          { method: 'POST' },
        )
      })

      it('sends the reserved "-" literal when name is empty (deactivate-all)', async () => {
        vi.mocked(fetch).mockResolvedValueOnce(new Response(null, { status: 204 }))

        await activateScript('acct-1', '', BASE_URL)

        expect(DEACTIVATE_ALL_SCRIPT_NAME).toBe('-')
        expect(fetch).toHaveBeenCalledWith(
          `${BASE_URL}/api/v1/accounts/acct-1/sieve/scripts/-/activate`,
          { method: 'POST' },
        )
      })

      it('throws ApiError with code script_rejected on a 422 response', async () => {
        vi.mocked(fetch).mockResolvedValueOnce(
          jsonResponse(422, { error: 'script_rejected', message: 'cannot activate: quota exceeded' }),
        )

        await expect(activateScript('acct-1', 'my-filters', BASE_URL)).rejects.toMatchObject({
          status: 422,
          code: 'script_rejected',
        })
      })
    })
  })

  describe('getSession', () => {
    it('GETs with credentials: include and parses a 200 SessionResponse', async () => {
      const session: SessionResponse = {
        userId: 'user-1',
        isAdministrator: false,
        twoFactorEnabled: true,
        accessToken: 'token-abc',
        accessTokenExpiresAt: '2026-07-28T10:10:00Z',
      }
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(200, session))

      const result = await getSession(BASE_URL)

      expect(fetch).toHaveBeenCalledWith(`${BASE_URL}/api/v1/auth/session`, {
        credentials: 'include',
      })
      expect(result).toEqual(session)
    })

    it('throws ApiError with status 401 when unauthenticated', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(
        jsonResponse(401, { error: 'unauthenticated', message: 'no active session' }),
      )

      await expect(getSession(BASE_URL)).rejects.toMatchObject({ status: 401 })
    })
  })

  describe('login', () => {
    const request: LoginRequest = { email: 'alice@example.com', password: 'hunter2' }

    it('POSTs the request with credentials: include and parses an "ok" result', async () => {
      const result: LoginResult = {
        status: 'ok',
        userId: 'user-1',
        accessToken: 'token-abc',
        accessTokenExpiresAt: '2026-07-28T10:10:00Z',
      }
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(200, result))

      const returned = await login(request, BASE_URL)

      expect(fetch).toHaveBeenCalledWith(`${BASE_URL}/api/v1/auth/login`, {
        method: 'POST',
        credentials: 'include',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(request),
      })
      expect(JSON.parse(String(vi.mocked(fetch).mock.calls[0][1]?.body))).toEqual({
        email: 'alice@example.com',
        password: 'hunter2',
      })
      expect(returned).toEqual(result)
    })

    it('parses a "two_factor_required" result', async () => {
      const result: LoginResult = { status: 'two_factor_required', pendingLoginToken: 'token-1' }
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(200, result))

      const returned = await login(request, BASE_URL)

      expect(returned).toEqual(result)
    })

    it('throws ApiError with status 401 and code invalid_credentials on rejected credentials', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(
        jsonResponse(401, { error: 'invalid_credentials', message: 'invalid credentials' }),
      )

      await expect(login(request, BASE_URL)).rejects.toMatchObject({
        status: 401,
        code: 'invalid_credentials',
      })
    })

    it('throws ApiError with status 502 and code imap_unavailable when the mail server is unreachable', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(
        jsonResponse(502, { error: 'imap_unavailable', message: 'server unreachable' }),
      )

      await expect(login(request, BASE_URL)).rejects.toMatchObject({
        status: 502,
        code: 'imap_unavailable',
      })
    })

    it('reads Retry-After into retryAfterSeconds on 429 too_many_attempts', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(
        new Response(JSON.stringify({ error: 'too_many_attempts', message: 'too many attempts' }), {
          status: 429,
          headers: { 'Content-Type': 'application/json', 'Retry-After': '120' },
        }),
      )

      await expect(login(request, BASE_URL)).rejects.toMatchObject({
        status: 429,
        code: 'too_many_attempts',
        retryAfterSeconds: 120,
      })
    })

    it('leaves retryAfterSeconds undefined on a 429 without Retry-After', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(
        jsonResponse(429, { error: 'too_many_attempts', message: 'too many attempts' }),
      )

      const err = await login(request, BASE_URL).catch((caught: unknown) => caught)

      expect(err).toBeInstanceOf(ApiError)
      expect(err).toMatchObject({ status: 429, code: 'too_many_attempts' })
      expect((err as ApiError).retryAfterSeconds).toBeUndefined()
    })

    it('leaves retryAfterSeconds undefined when a non-429 carries Retry-After', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(
        new Response(JSON.stringify({ error: 'imap_unavailable', message: 'server unreachable' }), {
          status: 502,
          headers: { 'Content-Type': 'application/json', 'Retry-After': '120' },
        }),
      )

      const err = await login(request, BASE_URL).catch((caught: unknown) => caught)

      expect(err).toBeInstanceOf(ApiError)
      expect(err).toMatchObject({ status: 502, code: 'imap_unavailable' })
      expect((err as ApiError).retryAfterSeconds).toBeUndefined()
    })
  })

  describe('completeTwoFactorLogin', () => {
    it('POSTs pendingLoginToken/code with credentials: include and parses an "ok" result', async () => {
      const result: LoginResult = {
        status: 'ok',
        userId: 'user-1',
        accessToken: 'token-abc',
        accessTokenExpiresAt: '2026-07-28T10:10:00Z',
      }
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(200, result))

      const returned = await completeTwoFactorLogin({ pendingLoginToken: 'token-1', code: '123456' }, BASE_URL)

      expect(fetch).toHaveBeenCalledWith(`${BASE_URL}/api/v1/auth/login/2fa`, {
        method: 'POST',
        credentials: 'include',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ pendingLoginToken: 'token-1', code: '123456' }),
      })
      expect(returned).toEqual(result)
    })

    it('throws ApiError with status 401 and code invalid_credentials on a wrong/expired code', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(
        jsonResponse(401, { error: 'invalid_credentials', message: 'invalid code' }),
      )

      await expect(
        completeTwoFactorLogin({ pendingLoginToken: 'token-1', code: '000000' }, BASE_URL),
      ).rejects.toMatchObject({ status: 401, code: 'invalid_credentials' })
    })
  })

  describe('logout', () => {
    it('POSTs with credentials: include and resolves on 204', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(new Response(null, { status: 204 }))

      await expect(logout(BASE_URL)).resolves.toBeUndefined()

      expect(fetch).toHaveBeenCalledWith(`${BASE_URL}/api/v1/auth/logout`, {
        method: 'POST',
        credentials: 'include',
      })
    })

    it('is idempotent — resolves without throwing on a repeat call', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(new Response(null, { status: 204 }))
      vi.mocked(fetch).mockResolvedValueOnce(new Response(null, { status: 204 }))

      await expect(logout(BASE_URL)).resolves.toBeUndefined()
      await expect(logout(BASE_URL)).resolves.toBeUndefined()
    })
  })

  describe('listAccounts', () => {
    it('GETs with a bearer Authorization header and parses accounts from a 200 response', async () => {
      const accounts: AccountListItem[] = [
        { id: 'acct-1', imapUsername: 'alice@example.com', isPrimary: true, credentialStatus: 'ok' },
        { id: 'acct-2', imapUsername: 'alice@example.org', isPrimary: false, credentialStatus: 'needs_update' },
      ]
      setAccessToken('token-abc')
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(200, { accounts }))

      const result = await listAccounts(BASE_URL)

      expect(fetch).toHaveBeenCalledWith(`${BASE_URL}/api/v1/accounts`, {
        headers: { Authorization: 'Bearer token-abc' },
      })
      expect(result).toEqual(accounts)
    })
  })

  describe('addAccount', () => {
    const cfg: AccountConfigRequest = {
      imap: { host: 'mail.example.org', port: 993, tlsMode: 'tls', username: 'alice@example.org', secret: 'hunter2' },
      smtp: { host: 'mail.example.org', port: 587, tlsMode: 'starttls', username: 'alice@example.org', secret: 'hunter2' },
      sieve: null,
    }

    it('POSTs the config with a bearer Authorization header and parses the created account on 201', async () => {
      setAccessToken('token-abc')
      const created: AccountListItem = {
        id: 'acct-2',
        imapUsername: 'alice@example.org',
        isPrimary: false,
        credentialStatus: 'ok',
      }
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(201, created))

      const result = await addAccount(cfg, BASE_URL)

      expect(fetch).toHaveBeenCalledWith(`${BASE_URL}/api/v1/accounts`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json', Authorization: 'Bearer token-abc' },
        body: JSON.stringify(cfg),
      })
      expect(result).toEqual(created)
    })

    it('throws ApiError with status 422 and code invalid_account when the live check fails', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(
        jsonResponse(422, { error: 'invalid_account', message: 'could not connect' }),
      )

      await expect(addAccount(cfg, BASE_URL)).rejects.toMatchObject({
        status: 422,
        code: 'invalid_account',
      })
    })
  })

  describe('addAccountByEmail', () => {
    it('POSTs {email, password} with a bearer Authorization header and parses the created account', async () => {
      setAccessToken('token-abc')
      const created: AccountListItem = {
        id: 'acct-3',
        imapUsername: 'bob@example.org',
        isPrimary: false,
        credentialStatus: 'ok',
      }
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(201, created))

      const result = await addAccountByEmail({ email: 'bob@example.org', password: 'hunter2' }, BASE_URL)

      expect(fetch).toHaveBeenCalledWith(`${BASE_URL}/api/v1/accounts`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json', Authorization: 'Bearer token-abc' },
        body: JSON.stringify({ email: 'bob@example.org', password: 'hunter2' }),
      })
      expect(JSON.parse(String(vi.mocked(fetch).mock.calls[0][1]?.body))).toEqual({
        email: 'bob@example.org',
        password: 'hunter2',
      })
      expect(result).toEqual(created)
    })

    it.each([
      ['account_not_allowed', 403],
      ['discovery_failed', 422],
    ] as const)('throws ApiError %s (%d)', async (code, status) => {
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(status, { error: code, message: code }))

      await expect(
        addAccountByEmail({ email: 'bob@example.org', password: 'hunter2' }, BASE_URL),
      ).rejects.toMatchObject({ status, code })
    })
  })

  describe('removeAccount', () => {
    it('DELETEs the correct URL and resolves on 204', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(new Response(null, { status: 204 }))

      await expect(removeAccount('acct-2', BASE_URL)).resolves.toBeUndefined()

      expect(fetch).toHaveBeenCalledWith(`${BASE_URL}/api/v1/accounts/acct-2`, {
        method: 'DELETE',
      })
    })

    it('percent-encodes the account id', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(new Response(null, { status: 204 }))

      await removeAccount('acct 2', BASE_URL)

      expect(fetch).toHaveBeenCalledWith(`${BASE_URL}/api/v1/accounts/acct%202`, {
        method: 'DELETE',
      })
    })

    it('throws ApiError with status 400 and code primary_account_immutable when removing the primary account', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(
        jsonResponse(400, { error: 'primary_account_immutable', message: 'cannot remove primary account' }),
      )

      await expect(removeAccount('acct-1', BASE_URL)).rejects.toMatchObject({
        status: 400,
        code: 'primary_account_immutable',
      })
    })

    it('throws ApiError with status 404 and code not_found for an unknown/foreign account', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(
        jsonResponse(404, { error: 'not_found', message: 'no such account' }),
      )

      await expect(removeAccount('acct-missing', BASE_URL)).rejects.toMatchObject({
        status: 404,
        code: 'not_found',
      })
    })
  })

  describe('updateAccountCredentials', () => {
    const cfg: AccountConfigRequest = {
      imap: { host: 'mail.example.org', port: 993, tlsMode: 'tls', username: 'alice@example.org', secret: 'newpass' },
      smtp: null,
      sieve: null,
    }

    it('PUTs the config and resolves on 204', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(new Response(null, { status: 204 }))

      await expect(updateAccountCredentials('acct-2', cfg, BASE_URL)).resolves.toBeUndefined()

      expect(fetch).toHaveBeenCalledWith(`${BASE_URL}/api/v1/accounts/acct-2/credentials`, {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(cfg),
      })
    })

    it('percent-encodes the account id', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(new Response(null, { status: 204 }))

      await updateAccountCredentials('acct 2', cfg, BASE_URL)

      expect(fetch).toHaveBeenCalledWith(
        `${BASE_URL}/api/v1/accounts/acct%202/credentials`,
        expect.objectContaining({ method: 'PUT' }),
      )
    })

    it('throws ApiError with status 422 and code invalid_account when the corrected details still fail live verification', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(
        jsonResponse(422, { error: 'invalid_account', message: 'could not connect' }),
      )

      await expect(updateAccountCredentials('acct-2', cfg, BASE_URL)).rejects.toMatchObject({
        status: 422,
        code: 'invalid_account',
      })
    })

    it('throws ApiError with status 404 and code not_found for an unknown/foreign account', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(
        jsonResponse(404, { error: 'not_found', message: 'no such account' }),
      )

      await expect(updateAccountCredentials('acct-missing', cfg, BASE_URL)).rejects.toMatchObject({
        status: 404,
        code: 'not_found',
      })
    })
  })

  describe('enrollTwoFactor', () => {
    it('POSTs and parses provisioningUri from a 200 response', async () => {
      const provisioningUri = 'otpauth://totp/Imapio:alice@example.com?secret=ABC&issuer=Imapio'
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(200, { provisioningUri }))

      const result = await enrollTwoFactor('testpass', BASE_URL)

      expect(fetch).toHaveBeenCalledWith(`${BASE_URL}/api/v1/auth/2fa/enroll`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ grant: 'testpass' }),
      })
      expect(result).toEqual({ provisioningUri })
    })
  })

  describe('verifyTwoFactor', () => {
    it('POSTs the code and parses recoveryCodes from a 200 response', async () => {
      const recoveryCodes = ['ABCD-1234', 'EFGH-5678']
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(200, { recoveryCodes }))

      const result = await verifyTwoFactor('123456', BASE_URL)

      expect(fetch).toHaveBeenCalledWith(`${BASE_URL}/api/v1/auth/2fa/verify`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ code: '123456' }),
      })
      expect(result).toEqual({ recoveryCodes })
    })

    it('throws ApiError with status 422 and code invalid_code on a wrong code', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(
        jsonResponse(422, { error: 'invalid_code', message: 'wrong code' }),
      )

      await expect(verifyTwoFactor('000000', BASE_URL)).rejects.toMatchObject({
        status: 422,
        code: 'invalid_code',
      })
    })
  })

  describe('disableTwoFactor', () => {
    it('POSTs and resolves on 204', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(new Response(null, { status: 204 }))

      await expect(disableTwoFactor('123456', BASE_URL)).resolves.toBeUndefined()

      expect(fetch).toHaveBeenCalledWith(`${BASE_URL}/api/v1/auth/2fa/disable`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ grant: '123456' }),
      })
    })
  })

  describe('regenerateRecoveryCodes', () => {
    it('POSTs and parses recoveryCodes from a 200 response', async () => {
      const recoveryCodes = ['WXYZ-9999']
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(200, { recoveryCodes }))

      const result = await regenerateRecoveryCodes('123456', BASE_URL)

      expect(fetch).toHaveBeenCalledWith(`${BASE_URL}/api/v1/auth/2fa/recovery-codes/regenerate`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ grant: '123456' }),
      })
      expect(result).toEqual({ recoveryCodes })
    })
  })

  describe('adminDisableTwoFactor', () => {
    it('POSTs to the correct URL and resolves on 204', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(new Response(null, { status: 204 }))

      await expect(adminDisableTwoFactor('user-1', BASE_URL)).resolves.toBeUndefined()

      expect(fetch).toHaveBeenCalledWith(`${BASE_URL}/api/v1/admin/users/user-1/2fa/disable`, {
        method: 'POST',
      })
    })

    it('percent-encodes the user id', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(new Response(null, { status: 204 }))

      await adminDisableTwoFactor('user 1', BASE_URL)

      expect(fetch).toHaveBeenCalledWith(`${BASE_URL}/api/v1/admin/users/user%201/2fa/disable`, {
        method: 'POST',
      })
    })

    it('throws ApiError with status 403 and code administrator_required for a non-administrator caller', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(
        jsonResponse(403, { error: 'administrator_required', message: 'not an administrator' }),
      )

      await expect(adminDisableTwoFactor('user-1', BASE_URL)).rejects.toMatchObject({
        status: 403,
        code: 'administrator_required',
      })
    })

    it('throws ApiError with status 404 and code not_found for an unknown user id', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(
        jsonResponse(404, { error: 'not_found', message: 'no such user' }),
      )

      await expect(adminDisableTwoFactor('missing', BASE_URL)).rejects.toMatchObject({
        status: 404,
        code: 'not_found',
      })
    })
  })

  describe('listRecoveryActions', () => {
    it('GETs and parses actions from a 200 response', async () => {
      const actions: RecoveryActionRow[] = [
        {
          id: 'action-1',
          administratorUserId: 'admin-1',
          affectedUserId: 'user-1',
          action: 'disable_two_factor',
          createdAt: '2026-07-27T10:00:00Z',
        },
      ]
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(200, { actions }))

      const result = await listRecoveryActions(BASE_URL)

      expect(fetch).toHaveBeenCalledWith(`${BASE_URL}/api/v1/admin/recovery-actions`, {})
      expect(result).toEqual(actions)
    })

    it('throws ApiError with status 403 and code administrator_required for a non-administrator caller', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(
        jsonResponse(403, { error: 'administrator_required', message: 'not an administrator' }),
      )

      await expect(listRecoveryActions(BASE_URL)).rejects.toMatchObject({
        status: 403,
        code: 'administrator_required',
      })
    })
  })

  describe('trusted senders (017)', () => {
    it('listTrustedSenders GETs and unwraps the senders', async () => {
      const senders = [{ address: 'alice@example.com', createdAt: '2026-01-01T00:00:00Z' }]
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(200, { senders }))

      await expect(listTrustedSenders(BASE_URL)).resolves.toEqual(senders)

      expect(fetch).toHaveBeenCalledWith(`${BASE_URL}/api/v1/trusted-senders`, {})
    })

    it('trustSender POSTs the lower-cased address and resolves on 204', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(new Response(null, { status: 204 }))

      await expect(trustSender('Alice@Example.COM', BASE_URL)).resolves.toBeUndefined()

      expect(fetch).toHaveBeenCalledWith(`${BASE_URL}/api/v1/trusted-senders`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ address: 'alice@example.com' }),
      })
    })

    it('trustSender throws ApiError 400 invalid_request for an invalid address', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(400, { error: 'invalid_request', message: 'bad address' }))

      await expect(trustSender('nobody', BASE_URL)).rejects.toMatchObject({ status: 400, code: 'invalid_request' })
    })

    it('untrustSender DELETEs the percent-encoded address and resolves on 204', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(new Response(null, { status: 204 }))

      await expect(untrustSender('bob+news@example.org', BASE_URL)).resolves.toBeUndefined()

      expect(fetch).toHaveBeenCalledWith(`${BASE_URL}/api/v1/trusted-senders/bob%2Bnews%40example.org`, {
        method: 'DELETE',
      })
    })
  })

  describe('access-token store', () => {
    it('attaches no Authorization header when no token has been set', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(200, { folders: [] }))

      await listFolders('acct-1', BASE_URL)

      expect(fetch).toHaveBeenCalledWith(`${BASE_URL}/api/v1/accounts/acct-1/folders`, {})
      expect(getAccessToken()).toBeNull()
    })

    it('attaches an Authorization: Bearer header once a token is set', async () => {
      setAccessToken('token-abc')
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(200, { folders: [] }))

      await listFolders('acct-1', BASE_URL)

      expect(fetch).toHaveBeenCalledWith(`${BASE_URL}/api/v1/accounts/acct-1/folders`, {
        headers: { Authorization: 'Bearer token-abc' },
      })
      expect(getAccessToken()).toBe('token-abc')
    })

    it('clears the token when set to null', () => {
      setAccessToken('token-abc')
      setAccessToken(null)

      expect(getAccessToken()).toBeNull()
    })
  })

  describe('authorizedFetch — silent refresh-and-retry on 401', () => {
    const url = `${BASE_URL}/api/v1/accounts/acct-1/folders`

    it('refreshes the token exactly once via getSession and retries the original request', async () => {
      setAccessToken('stale-token')

      vi.mocked(fetch)
        // 1) original request, attached with the stale token, comes back 401.
        .mockResolvedValueOnce(jsonResponse(401, { error: 'unauthenticated', message: 'expired' }))
        // 2) the internal getSession() refresh call succeeds with a fresh token.
        .mockResolvedValueOnce(
          jsonResponse(200, {
            userId: 'user-1',
            isAdministrator: false,
            twoFactorEnabled: false,
            accessToken: 'fresh-token',
            accessTokenExpiresAt: '2026-07-28T10:20:00Z',
          }),
        )
        // 3) the retried original request, now with the fresh token, succeeds.
        .mockResolvedValueOnce(jsonResponse(200, { folders: [] }))

      const result = await listFolders('acct-1', BASE_URL)

      expect(result).toEqual({ folders: [] })
      expect(fetch).toHaveBeenCalledTimes(3)
      expect(fetch).toHaveBeenNthCalledWith(1, url, { headers: { Authorization: 'Bearer stale-token' } })
      expect(fetch).toHaveBeenNthCalledWith(2, `${BASE_URL}/api/v1/auth/session`, { credentials: 'include' })
      expect(fetch).toHaveBeenNthCalledWith(3, url, { headers: { Authorization: 'Bearer fresh-token' } })
      expect(getAccessToken()).toBe('fresh-token')
    })

    it('notifies the registered onRefreshed handler with the fresh SessionResponse', async () => {
      setAccessToken('stale-token')
      const onRefreshed = vi.fn()
      const onExpired = vi.fn()
      setSessionRefreshHandlers({ onRefreshed, onExpired })

      const freshSession = {
        userId: 'user-1',
        isAdministrator: true,
        twoFactorEnabled: true,
        accessToken: 'fresh-token',
        accessTokenExpiresAt: '2026-07-28T10:20:00Z',
      }

      vi.mocked(fetch)
        .mockResolvedValueOnce(jsonResponse(401, { error: 'unauthenticated', message: 'expired' }))
        .mockResolvedValueOnce(jsonResponse(200, freshSession))
        .mockResolvedValueOnce(jsonResponse(200, { folders: [] }))

      await listFolders('acct-1', BASE_URL)

      expect(onRefreshed).toHaveBeenCalledTimes(1)
      expect(onRefreshed).toHaveBeenCalledWith(freshSession)
      expect(onExpired).not.toHaveBeenCalled()
    })

    it('does not loop — a retried request that 401s again is propagated as-is', async () => {
      setAccessToken('stale-token')

      vi.mocked(fetch)
        .mockResolvedValueOnce(jsonResponse(401, { error: 'unauthenticated', message: 'expired' }))
        .mockResolvedValueOnce(
          jsonResponse(200, {
            userId: 'user-1',
            isAdministrator: false,
            twoFactorEnabled: false,
            accessToken: 'fresh-token',
            accessTokenExpiresAt: '2026-07-28T10:20:00Z',
          }),
        )
        .mockResolvedValueOnce(jsonResponse(401, { error: 'unauthenticated', message: 'still expired' }))

      await expect(listFolders('acct-1', BASE_URL)).rejects.toMatchObject({
        status: 401,
        code: 'unauthenticated',
      })
      expect(fetch).toHaveBeenCalledTimes(3)
    })

    it('propagates the original 401 without looping when the refresh call itself fails', async () => {
      setAccessToken('stale-token')
      const onExpired = vi.fn()
      setSessionRefreshHandlers({ onRefreshed: vi.fn(), onExpired })

      vi.mocked(fetch)
        .mockResolvedValueOnce(jsonResponse(401, { error: 'unauthenticated', message: 'expired' }))
        .mockResolvedValueOnce(jsonResponse(401, { error: 'unauthenticated', message: 'no active session' }))

      await expect(listFolders('acct-1', BASE_URL)).rejects.toMatchObject({
        status: 401,
        code: 'unauthenticated',
      })
      // Exactly 2 calls: the original attempt and the failed refresh — no retry attempted.
      expect(fetch).toHaveBeenCalledTimes(2)
      expect(onExpired).toHaveBeenCalledTimes(1)
    })

    it('does not refresh on a 409 reauth_required and rejects with that code', async () => {
      setAccessToken('valid-token')
      const onRefreshed = vi.fn()
      const onExpired = vi.fn()
      setSessionRefreshHandlers({ onRefreshed, onExpired })

      vi.mocked(fetch).mockResolvedValueOnce(
        jsonResponse(409, { error: 'reauth_required', message: 'mail server rejected credentials' }),
      )

      const err = await listFolders('acct-1', BASE_URL).catch((e: unknown) => e)

      expect(err).toBeInstanceOf(ApiError)
      expect(err).toMatchObject({ status: 409, code: 'reauth_required' })
      expect(fetch).toHaveBeenCalledTimes(1)
      expect(fetch).toHaveBeenCalledWith(url, { headers: { Authorization: 'Bearer valid-token' } })
      expect(onRefreshed).not.toHaveBeenCalled()
      expect(onExpired).not.toHaveBeenCalled()
      expect(getAccessToken()).toBe('valid-token')
    })

    describe('single-flight refresh (F8)', () => {
      const sessionUrl = `${BASE_URL}/api/v1/auth/session`
      const freshSession = {
        userId: 'user-1',
        isAdministrator: false,
        twoFactorEnabled: false,
        accessToken: 'fresh-token',
        accessTokenExpiresAt: '2026-07-28T10:20:00Z',
      }

      function authHeader(init: RequestInit | undefined): string | undefined {
        return (init?.headers as Record<string, string> | undefined)?.Authorization
      }

      // Folder calls 401 with the stale token and succeed with the fresh one; the
      // session call waits until the test answers it.
      function mockConcurrentRefresh(): { answerSession: (response: Response) => void } {
        let answerSession: (response: Response) => void = () => {}
        const sessionResponse = new Promise<Response>((resolve) => {
          answerSession = resolve
        })
        vi.mocked(fetch).mockImplementation((input, init) => {
          if (String(input) === sessionUrl) return sessionResponse
          if (authHeader(init) === 'Bearer fresh-token') {
            return Promise.resolve(jsonResponse(200, { folders: [] }))
          }
          return Promise.resolve(jsonResponse(401, { error: 'unauthenticated', message: 'expired' }))
        })
        return { answerSession: (response) => answerSession(response) }
      }

      function sessionCalls(): number {
        return vi.mocked(fetch).mock.calls.filter(([input]) => String(input) === sessionUrl).length
      }

      function folderCalls(): number {
        return vi.mocked(fetch).mock.calls.filter(([input]) => String(input) === url).length
      }

      it('three concurrent 401s share one refresh', async () => {
        setAccessToken('stale-token')
        const onRefreshed = vi.fn()
        setSessionRefreshHandlers({ onRefreshed, onExpired: vi.fn() })
        const { answerSession } = mockConcurrentRefresh()

        const calls = [listFolders('acct-1', BASE_URL), listFolders('acct-1', BASE_URL), listFolders('acct-1', BASE_URL)]
        await vi.waitFor(() => expect(folderCalls()).toBe(3))
        answerSession(jsonResponse(200, freshSession))

        await expect(Promise.all(calls)).resolves.toEqual([{ folders: [] }, { folders: [] }, { folders: [] }])
        expect(sessionCalls()).toBe(1)
        expect(onRefreshed).toHaveBeenCalledTimes(1)
        expect(getAccessToken()).toBe('fresh-token')
      })

      it('a 503 on refresh keeps the user signed in and rejects the original call', async () => {
        setAccessToken('stale-token')
        const onExpired = vi.fn()
        setSessionRefreshHandlers({ onRefreshed: vi.fn(), onExpired })

        vi.mocked(fetch)
          .mockResolvedValueOnce(jsonResponse(401, { error: 'unauthenticated', message: 'expired' }))
          .mockResolvedValueOnce(jsonResponse(503, { error: 'internal', message: 'unavailable' }))

        await expect(listFolders('acct-1', BASE_URL)).rejects.toMatchObject({ status: 503 })
        expect(onExpired).not.toHaveBeenCalled()
        expect(getAccessToken()).toBe('stale-token')
      })

      it('a network failure on refresh keeps the user signed in and rejects the original call', async () => {
        setAccessToken('stale-token')
        const onExpired = vi.fn()
        setSessionRefreshHandlers({ onRefreshed: vi.fn(), onExpired })

        vi.mocked(fetch)
          .mockResolvedValueOnce(jsonResponse(401, { error: 'unauthenticated', message: 'expired' }))
          .mockRejectedValueOnce(new TypeError('Failed to fetch'))

        await expect(listFolders('acct-1', BASE_URL)).rejects.toBeInstanceOf(TypeError)
        expect(onExpired).not.toHaveBeenCalled()
      })

      it('a 401 from the session endpoint signs out once for concurrent callers', async () => {
        setAccessToken('stale-token')
        const onExpired = vi.fn()
        setSessionRefreshHandlers({ onRefreshed: vi.fn(), onExpired })
        const { answerSession } = mockConcurrentRefresh()

        const calls = [listFolders('acct-1', BASE_URL), listFolders('acct-1', BASE_URL), listFolders('acct-1', BASE_URL)]
        await vi.waitFor(() => expect(folderCalls()).toBe(3))
        answerSession(jsonResponse(401, { error: 'unauthenticated', message: 'no active session' }))

        const results = await Promise.allSettled(calls)
        for (const result of results) {
          expect(result).toMatchObject({ status: 'rejected', reason: { status: 401, code: 'unauthenticated' } })
        }
        expect(sessionCalls()).toBe(1)
        expect(onExpired).toHaveBeenCalledTimes(1)
      })

      it('starts a new refresh after the previous one settled', async () => {
        setAccessToken('stale-token')
        setSessionRefreshHandlers({ onRefreshed: vi.fn(), onExpired: vi.fn() })

        vi.mocked(fetch)
          .mockResolvedValueOnce(jsonResponse(401, { error: 'unauthenticated', message: 'expired' }))
          .mockResolvedValueOnce(jsonResponse(503, { error: 'internal', message: 'unavailable' }))
          .mockResolvedValueOnce(jsonResponse(401, { error: 'unauthenticated', message: 'expired' }))
          .mockResolvedValueOnce(jsonResponse(200, freshSession))
          .mockResolvedValueOnce(jsonResponse(200, { folders: [] }))

        await expect(listFolders('acct-1', BASE_URL)).rejects.toMatchObject({ status: 503 })
        await expect(listFolders('acct-1', BASE_URL)).resolves.toEqual({ folders: [] })
        expect(getAccessToken()).toBe('fresh-token')
      })
    })
  })

  describe('connection reporter (013)', () => {
    let reporter: ReturnType<typeof vi.fn<(report: ConnectionReport) => void>>

    beforeEach(() => {
      reporter = vi.fn<(report: ConnectionReport) => void>()
      setConnectionReporter(reporter)
    })

    afterEach(() => {
      setConnectionReporter(null)
    })

    const unavailable = () => jsonResponse(502, { error: 'imap_unavailable', message: 'down' })

    it('reports a 502 imap_unavailable on a mail route as unavailable for that account', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(unavailable())

      await expect(listFolders('acct-1', BASE_URL)).rejects.toMatchObject({ status: 502, code: 'imap_unavailable' })

      await vi.waitFor(() => expect(reporter).toHaveBeenCalledWith({ accountId: 'acct-1', kind: 'unavailable' }))
      expect(reporter).toHaveBeenCalledTimes(1)
    })

    it('reports a 2xx on a mail route as ok', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(200, { messages: [], total: 0, uidValidity: 1 }))

      await listMessages('acct-2', 'INBOX', {}, BASE_URL)

      expect(reporter).toHaveBeenCalledWith({ accountId: 'acct-2', kind: 'ok' })
    })

    it.each([
      ['folders', `${BASE_URL}/api/v1/accounts/a%2Fb/folders`, 'a/b'],
      ['messages', `${BASE_URL}/api/v1/accounts/acct-1/folders/INBOX/messages/4/flags`, 'acct-1'],
      ['search', `${BASE_URL}/api/v1/accounts/acct-1/search?q=x`, 'acct-1'],
      ['bulk', `${BASE_URL}/api/v1/accounts/acct-1/messages/bulk`, 'acct-1'],
      ['drafts', `${BASE_URL}/api/v1/accounts/acct-1/drafts/3`, 'acct-1'],
      ['trash', `${BASE_URL}/api/v1/accounts/acct-1/trash/empty`, 'acct-1'],
      ['relative', `/api/v1/accounts/acct-1/folders`, 'acct-1'],
    ])('classifies %s as a mail route', async (_name, url, accountId) => {
      vi.mocked(fetch).mockResolvedValueOnce(new Response(null, { status: 204 }))

      await authorizedFetch(url, {}, BASE_URL)

      expect(reporter).toHaveBeenCalledWith({ accountId, kind: 'ok' })
    })

    it.each([
      ['sieve', `${BASE_URL}/api/v1/accounts/acct-1/sieve/scripts`],
      ['send (SMTP)', `${BASE_URL}/api/v1/accounts/acct-1/messages`],
      ['accounts list', `${BASE_URL}/api/v1/accounts`],
      ['account', `${BASE_URL}/api/v1/accounts/acct-1`],
      ['credentials', `${BASE_URL}/api/v1/accounts/acct-1/credentials`],
      ['2fa', `${BASE_URL}/api/v1/auth/2fa/enroll`],
      ['admin', `${BASE_URL}/api/v1/admin/recovery-actions`],
    ])('ignores %s, ok or imap_unavailable', async (_name, url) => {
      vi.mocked(fetch).mockResolvedValueOnce(new Response(null, { status: 200 }))
      await authorizedFetch(url, {}, BASE_URL)
      vi.mocked(fetch).mockResolvedValueOnce(unavailable())
      const response = await authorizedFetch(url, {}, BASE_URL)
      await response.json()
      await new Promise((resolve) => setTimeout(resolve, 0))

      expect(reporter).not.toHaveBeenCalled()
    })

    it('does not report a started events stream as ok', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(new Response(null, { status: 200 }))

      await authorizedFetch(`${BASE_URL}/api/v1/accounts/acct-1/events?folder=INBOX`, {}, BASE_URL)
      await new Promise((resolve) => setTimeout(resolve, 0))

      expect(reporter).not.toHaveBeenCalled()
    })

    it('reports a 502 imap_unavailable on the events route as unavailable', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(unavailable())

      await authorizedFetch(`${BASE_URL}/api/v1/accounts/acct-1/events?folder=INBOX`, {}, BASE_URL)

      await vi.waitFor(() => expect(reporter).toHaveBeenCalledWith({ accountId: 'acct-1', kind: 'unavailable' }))
    })

    it('reports a 409 reauth_required as refused', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(409, { error: 'reauth_required', message: 'x' }))

      await expect(listFolders('acct-1', BASE_URL)).rejects.toBeInstanceOf(ApiError)

      await vi.waitFor(() => expect(reporter).toHaveBeenCalledWith({ accountId: 'acct-1', kind: 'refused' }))
    })

    it('ignores other 409s, other 502s and other errors', async () => {
      vi.mocked(fetch)
        .mockResolvedValueOnce(jsonResponse(409, { error: 'uid_validity_changed', message: 'x' }))
        .mockResolvedValueOnce(jsonResponse(502, { error: 'internal_error', message: 'x' }))
        .mockResolvedValueOnce(new Response('Bad Gateway', { status: 502 }))
        .mockResolvedValueOnce(jsonResponse(404, { error: 'not_found', message: 'x' }))

      for (let i = 0; i < 4; i++) {
        await expect(listFolders('acct-1', BASE_URL)).rejects.toBeInstanceOf(ApiError)
      }
      await new Promise((resolve) => setTimeout(resolve, 0))

      expect(reporter).not.toHaveBeenCalled()
    })

    it('leaves the 502 body readable for the caller', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(unavailable())

      const response = await authorizedFetch(`${BASE_URL}/api/v1/accounts/acct-1/folders`, {}, BASE_URL)

      await expect(response.json()).resolves.toEqual({ error: 'imap_unavailable', message: 'down' })
      await vi.waitFor(() => expect(reporter).toHaveBeenCalledWith({ accountId: 'acct-1', kind: 'unavailable' }))
    })

    it('reports nothing once unregistered', async () => {
      setConnectionReporter(null)
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(200, { folders: [], specialFolders: {} }))

      await listFolders('acct-1', BASE_URL)

      expect(reporter).not.toHaveBeenCalled()
    })
  })

  describe('Imapio reporter (013)', () => {
    let reporter: ReturnType<typeof vi.fn<(down: boolean) => void>>
    let onLine: ReturnType<typeof vi.spyOn>

    beforeEach(() => {
      reporter = vi.fn<(down: boolean) => void>()
      setImapioReporter(reporter)
      onLine = vi.spyOn(window.navigator, 'onLine', 'get').mockReturnValue(true)
    })

    afterEach(() => {
      setImapioReporter(null)
      onLine.mockRestore()
    })

    it('reports Imapio down on a network failure while online, and up on any later response', async () => {
      vi.mocked(fetch).mockRejectedValueOnce(new TypeError('Failed to fetch'))
      await expect(listFolders('acct-1', BASE_URL)).rejects.toBeInstanceOf(TypeError)
      expect(reporter).toHaveBeenLastCalledWith(true)

      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(404, { error: 'not_found', message: 'no' }))
      await expect(listFolders('acct-1', BASE_URL)).rejects.toMatchObject({ status: 404 })
      expect(reporter).toHaveBeenLastCalledWith(false)
    })

    it('does not report Imapio down on a network failure while offline', async () => {
      onLine.mockReturnValue(false)
      vi.mocked(fetch).mockRejectedValueOnce(new TypeError('Failed to fetch'))
      await expect(listFolders('acct-1', BASE_URL)).rejects.toBeInstanceOf(TypeError)
      expect(reporter).not.toHaveBeenCalledWith(true)
    })

    it('does not report an abort as Imapio down', async () => {
      vi.mocked(fetch).mockRejectedValueOnce(new DOMException('aborted', 'AbortError'))
      await expect(listFolders('acct-1', BASE_URL)).rejects.toMatchObject({ name: 'AbortError' })
      expect(reporter).not.toHaveBeenCalled()
    })

    it('reports a network failure on the session endpoint too', async () => {
      vi.mocked(fetch).mockRejectedValueOnce(new TypeError('Failed to fetch'))
      await expect(getSession(BASE_URL)).rejects.toBeInstanceOf(TypeError)
      expect(reporter).toHaveBeenLastCalledWith(true)
    })

    it('counts a JSON 5xx as Imapio answering, but not a proxy error page', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(
        new Response('<html>Bad Gateway</html>', { status: 502, headers: { 'Content-Type': 'text/html' } }),
      )
      await expect(listFolders('acct-1', BASE_URL)).rejects.toMatchObject({ status: 502 })
      expect(reporter).not.toHaveBeenCalled()

      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(502, { error: 'imap_unavailable', message: 'down' }))
      await expect(listFolders('acct-1', BASE_URL)).rejects.toMatchObject({ status: 502 })
      expect(reporter).toHaveBeenLastCalledWith(false)
    })
  })

  describe('downloadAuthorizedFile', () => {
    const originalCreate = URL.createObjectURL
    const originalRevoke = URL.revokeObjectURL

    afterEach(() => {
      vi.useRealTimers()
      URL.createObjectURL = originalCreate
      URL.revokeObjectURL = originalRevoke
    })

    it('revokes the object URL only after a delay, not right after the click (F20)', async () => {
      vi.useFakeTimers()
      const createObjectURL = vi.fn(() => 'blob:http://localhost/one')
      const revokeObjectURL = vi.fn()
      URL.createObjectURL = createObjectURL
      URL.revokeObjectURL = revokeObjectURL
      const click = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {})
      vi.mocked(fetch).mockResolvedValueOnce(new Response('raw', { status: 200 }))

      await downloadAuthorizedFile(`${BASE_URL}/file`, 'message.eml', BASE_URL)

      expect(click).toHaveBeenCalledTimes(1)
      expect(revokeObjectURL).not.toHaveBeenCalled()
      vi.advanceTimersByTime(60_000)
      expect(revokeObjectURL).toHaveBeenCalledWith('blob:http://localhost/one')
      click.mockRestore()
    })
  })
})
