import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import {
  activateScript,
  addAccount,
  adminDisableTwoFactor,
  ApiError,
  completeTwoFactorLogin,
  deleteScript,
  DEACTIVATE_ALL_SCRIPT_NAME,
  disableTwoFactor,
  enrollTwoFactor,
  fetchBodyPartUrl,
  getScript,
  getSession,
  listAccounts,
  listFolders,
  listMessages,
  listRecoveryActions,
  listScripts,
  login,
  logout,
  putScript,
  regenerateRecoveryCodes,
  removeAccount,
  sendMessage,
  updateAccountCredentials,
  verifyTwoFactor,
} from '@/lib/api'
import type {
  AccountConfigRequest,
  AccountListItem,
  Folder,
  LoginRequest,
  LoginResult,
  MessageSummary,
  RecoveryActionRow,
  ScriptSummary,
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
  })

  afterEach(() => {
    vi.unstubAllGlobals()
  })

  describe('listFolders', () => {
    it('builds the correct URL and parses folders from a 200 response', async () => {
      const folders: Folder[] = [
        {
          name: 'INBOX',
          delimiter: '/',
          attributes: ['\\HasNoChildren'],
          uidValidity: 12345,
          exists: 42,
          unseen: 3,
        },
      ]
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(200, { folders }))

      const result = await listFolders('acct-1', BASE_URL)

      expect(fetch).toHaveBeenCalledWith(`${BASE_URL}/api/v1/accounts/acct-1/folders`)
      expect(result).toEqual(folders)
    })
  })

  describe('listMessages', () => {
    const messages: MessageSummary[] = [
      {
        uid: 991,
        envelope: {
          from: ['a@example.com'],
          to: ['b@example.com'],
          subject: 'Hi',
          date: '2026-07-24T10:00:00Z',
        },
        flags: ['\\Seen'],
        size: 4096,
      },
    ]

    it('includes limit and before query params when provided', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(200, { messages }))

      const result = await listMessages('acct-1', 'INBOX', { limit: 25, before: 100 }, BASE_URL)

      expect(fetch).toHaveBeenCalledWith(
        `${BASE_URL}/api/v1/accounts/acct-1/folders/INBOX/messages?limit=25&before=100`,
      )
      expect(result).toEqual(messages)
    })

    it('omits limit and before query params when not provided', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(200, { messages }))

      const result = await listMessages('acct-1', 'INBOX', {}, BASE_URL)

      expect(fetch).toHaveBeenCalledWith(`${BASE_URL}/api/v1/accounts/acct-1/folders/INBOX/messages`)
      expect(result).toEqual(messages)
    })

    it('percent-encodes the folder name', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(200, { messages }))

      await listMessages('acct-1', 'Sent Items', {}, BASE_URL)

      expect(fetch).toHaveBeenCalledWith(
        `${BASE_URL}/api/v1/accounts/acct-1/folders/Sent%20Items/messages`,
      )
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
      ['reauth_required', 401],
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
      }
    }

    function partialRejectResponse(): SendMessageResponse {
      return {
        accepted: ['good@example.com'],
        rejected: { 'bad@example.com': '550 no such user' },
        messageId: '<def@imapio>',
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
      ['reauth_required', 401],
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

        expect(fetch).toHaveBeenCalledWith(`${BASE_URL}/api/v1/accounts/acct-1/sieve/scripts`)
        expect(result).toEqual(scripts)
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

        expect(fetch).toHaveBeenCalledWith(`${BASE_URL}/api/v1/accounts/acct-1/sieve/scripts/my-filters`)
        expect(result).toEqual(script)
      })

      it('percent-encodes the script name', async () => {
        const script: SieveScript = { name: 'my filters', content: '', active: false }
        vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(200, script))

        await getScript('acct-1', 'my filters', BASE_URL)

        expect(fetch).toHaveBeenCalledWith(`${BASE_URL}/api/v1/accounts/acct-1/sieve/scripts/my%20filters`)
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
        ['reauth_required', 401],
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
    const request: LoginRequest = {
      imapHost: 'imap.example.com',
      imapPort: 993,
      imapTlsMode: 'tls',
      imapUsername: 'alice@example.com',
      imapPassword: 'hunter2',
    }

    it('POSTs the request with credentials: include and parses an "ok" result', async () => {
      const result: LoginResult = { status: 'ok', userId: 'user-1' }
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(200, result))

      const returned = await login(request, BASE_URL)

      expect(fetch).toHaveBeenCalledWith(`${BASE_URL}/api/v1/auth/login`, {
        method: 'POST',
        credentials: 'include',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(request),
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
  })

  describe('completeTwoFactorLogin', () => {
    it('POSTs pendingLoginToken/code with credentials: include and parses an "ok" result', async () => {
      const result: LoginResult = { status: 'ok', userId: 'user-1' }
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
    it('GETs with credentials: include and parses accounts from a 200 response', async () => {
      const accounts: AccountListItem[] = [
        { id: 'acct-1', imapUsername: 'alice@example.com', isPrimary: true, credentialStatus: 'ok' },
        { id: 'acct-2', imapUsername: 'alice@hobby.example', isPrimary: false, credentialStatus: 'needs_update' },
      ]
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(200, { accounts }))

      const result = await listAccounts(BASE_URL)

      expect(fetch).toHaveBeenCalledWith(`${BASE_URL}/api/v1/accounts`, { credentials: 'include' })
      expect(result).toEqual(accounts)
    })
  })

  describe('addAccount', () => {
    const cfg: AccountConfigRequest = {
      imap: { host: 'mail.hobby.example', port: 993, tlsMode: 'tls', username: 'alice@hobby.example', secret: 'hunter2' },
      smtp: { host: 'mail.hobby.example', port: 587, tlsMode: 'starttls', username: 'alice@hobby.example', secret: 'hunter2' },
      sieve: null,
    }

    it('POSTs the config with credentials: include and parses the created account on 201', async () => {
      const created: AccountListItem = {
        id: 'acct-2',
        imapUsername: 'alice@hobby.example',
        isPrimary: false,
        credentialStatus: 'ok',
      }
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(201, created))

      const result = await addAccount(cfg, BASE_URL)

      expect(fetch).toHaveBeenCalledWith(`${BASE_URL}/api/v1/accounts`, {
        method: 'POST',
        credentials: 'include',
        headers: { 'Content-Type': 'application/json' },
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

  describe('removeAccount', () => {
    it('DELETEs the correct URL with credentials: include and resolves on 204', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(new Response(null, { status: 204 }))

      await expect(removeAccount('acct-2', BASE_URL)).resolves.toBeUndefined()

      expect(fetch).toHaveBeenCalledWith(`${BASE_URL}/api/v1/accounts/acct-2`, {
        method: 'DELETE',
        credentials: 'include',
      })
    })

    it('percent-encodes the account id', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(new Response(null, { status: 204 }))

      await removeAccount('acct 2', BASE_URL)

      expect(fetch).toHaveBeenCalledWith(`${BASE_URL}/api/v1/accounts/acct%202`, {
        method: 'DELETE',
        credentials: 'include',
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
      imap: { host: 'mail.hobby.example', port: 993, tlsMode: 'tls', username: 'alice@hobby.example', secret: 'newpass' },
      smtp: null,
      sieve: null,
    }

    it('PUTs the config with credentials: include and resolves on 204', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(new Response(null, { status: 204 }))

      await expect(updateAccountCredentials('acct-2', cfg, BASE_URL)).resolves.toBeUndefined()

      expect(fetch).toHaveBeenCalledWith(`${BASE_URL}/api/v1/accounts/acct-2/credentials`, {
        method: 'PUT',
        credentials: 'include',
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
    it('POSTs with credentials: include and parses provisioningUri from a 200 response', async () => {
      const provisioningUri = 'otpauth://totp/Imapio:alice@example.com?secret=ABC&issuer=Imapio'
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(200, { provisioningUri }))

      const result = await enrollTwoFactor(BASE_URL)

      expect(fetch).toHaveBeenCalledWith(`${BASE_URL}/api/v1/auth/2fa/enroll`, {
        method: 'POST',
        credentials: 'include',
      })
      expect(result).toEqual({ provisioningUri })
    })
  })

  describe('verifyTwoFactor', () => {
    it('POSTs the code with credentials: include and parses recoveryCodes from a 200 response', async () => {
      const recoveryCodes = ['ABCD-1234', 'EFGH-5678']
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(200, { recoveryCodes }))

      const result = await verifyTwoFactor('123456', BASE_URL)

      expect(fetch).toHaveBeenCalledWith(`${BASE_URL}/api/v1/auth/2fa/verify`, {
        method: 'POST',
        credentials: 'include',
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
    it('POSTs with credentials: include and resolves on 204', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(new Response(null, { status: 204 }))

      await expect(disableTwoFactor(BASE_URL)).resolves.toBeUndefined()

      expect(fetch).toHaveBeenCalledWith(`${BASE_URL}/api/v1/auth/2fa/disable`, {
        method: 'POST',
        credentials: 'include',
      })
    })
  })

  describe('regenerateRecoveryCodes', () => {
    it('POSTs with credentials: include and parses recoveryCodes from a 200 response', async () => {
      const recoveryCodes = ['WXYZ-9999']
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(200, { recoveryCodes }))

      const result = await regenerateRecoveryCodes(BASE_URL)

      expect(fetch).toHaveBeenCalledWith(`${BASE_URL}/api/v1/auth/2fa/recovery-codes/regenerate`, {
        method: 'POST',
        credentials: 'include',
      })
      expect(result).toEqual({ recoveryCodes })
    })
  })

  describe('adminDisableTwoFactor', () => {
    it('POSTs to the correct URL with credentials: include and resolves on 204', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(new Response(null, { status: 204 }))

      await expect(adminDisableTwoFactor('user-1', BASE_URL)).resolves.toBeUndefined()

      expect(fetch).toHaveBeenCalledWith(`${BASE_URL}/api/v1/admin/users/user-1/2fa/disable`, {
        method: 'POST',
        credentials: 'include',
      })
    })

    it('percent-encodes the user id', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(new Response(null, { status: 204 }))

      await adminDisableTwoFactor('user 1', BASE_URL)

      expect(fetch).toHaveBeenCalledWith(`${BASE_URL}/api/v1/admin/users/user%201/2fa/disable`, {
        method: 'POST',
        credentials: 'include',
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
    it('GETs with credentials: include and parses actions from a 200 response', async () => {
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

      expect(fetch).toHaveBeenCalledWith(`${BASE_URL}/api/v1/admin/recovery-actions`, {
        credentials: 'include',
      })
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
})
