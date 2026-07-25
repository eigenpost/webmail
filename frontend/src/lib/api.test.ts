import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError, fetchBodyPartUrl, listFolders, listMessages } from '@/lib/api'
import type { Folder, MessageSummary } from '@/lib/api-types'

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
})
