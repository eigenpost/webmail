import { afterEach, describe, expect, it } from 'vitest'
import { setLanguage } from '@/i18n'
import { throwApiError } from '@/lib/api'

function errorResponse(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
}

// Responses keep the server's English; the UI shows the code's phrase from the active language when
// there is one.
describe('error text', () => {
  afterEach(async () => {
    await setLanguage('en')
  })

  it('shows the phrase for a known code in another language', async () => {
    await setLanguage('de')
    await expect(
      throwApiError(errorResponse(401, { error: 'invalid_password', message: 'wrong password' })),
    ).rejects.toMatchObject({ code: 'invalid_password', message: 'Falsches Passwort' })
  })

  it("shows the server's message in English", async () => {
    await expect(
      throwApiError(errorResponse(409, { error: 'conflict', message: 'a folder named Receipts already exists' })),
    ).rejects.toMatchObject({ code: 'conflict', message: 'a folder named Receipts already exists' })
  })

  it("shows the server's message for a code without a phrase", async () => {
    await setLanguage('de')
    await expect(
      throwApiError(errorResponse(400, { error: 'something_new', message: 'name is required' })),
    ).rejects.toMatchObject({ code: 'something_new', message: 'name is required' })
  })

  it('shows the generic failure in the active language without a message', async () => {
    await setLanguage('de')
    await expect(throwApiError(new Response('not json', { status: 502 }))).rejects.toMatchObject({
      status: 502,
      code: undefined,
      message: 'Anfrage fehlgeschlagen (Status 502)',
    })
  })
})
