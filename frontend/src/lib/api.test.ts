import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import {
  activateScript,
  ApiError,
  deleteScript,
  DEACTIVATE_ALL_SCRIPT_NAME,
  fetchBodyPartUrl,
  getScript,
  listFolders,
  listMessages,
  listScripts,
  putScript,
  sendMessage,
} from '@/lib/api'
import type { Folder, MessageSummary, ScriptSummary, SendMessageResponse, SieveScript } from '@/lib/api-types'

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
})
