// Setting up an install from the browser before its first administrator exists
// (docs/api/setup-and-settings.md). These routes need no session; all but the first need the setup
// cookie `POST setup/code` sets.
import type { LoginResult, SetupServerRequest, SetupServerResult, SetupState } from './types'
import { DEFAULT_BASE_URL, authorizedFetch, send, throwApiError } from './core'

const SETUP = '/api/v1/setup'

async function post(path: string, body: unknown, baseUrl: string): Promise<Response> {
  const response = await send(`${baseUrl}${SETUP}${path}`, {
    method: 'POST',
    credentials: 'include',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
  })
  if (!response.ok) {
    await throwApiError(response)
  }
  return response
}

/** GET /api/v1/setup: whether setup is needed, the screen it stopped at, and whether a bundled server is here. */
export async function getSetup(baseUrl: string = DEFAULT_BASE_URL): Promise<SetupState> {
  const response = await send(`${baseUrl}${SETUP}`, { method: 'GET', credentials: 'include' })
  if (!response.ok) {
    await throwApiError(response)
  }
  return (await response.json()) as SetupState
}

/** POST /api/v1/setup/code: `403 setup_code_invalid` for a wrong code; sets the setup cookie. */
export async function enterSetupCode(code: string, baseUrl: string = DEFAULT_BASE_URL): Promise<void> {
  await post('/code', { code }, baseUrl)
}

/** POST /api/v1/setup/server: `422 mail_server_unreachable` names `which` didn't answer. */
export async function setupServer(request: SetupServerRequest, baseUrl: string = DEFAULT_BASE_URL): Promise<SetupServerResult> {
  const response = await post('/server', request, baseUrl)
  return (await response.json()) as SetupServerResult
}

/** POST /api/v1/setup/administrator: answers as sign-in does, with the session cookie. */
export async function setupAdministrator(
  address: string,
  password: string,
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<LoginResult> {
  const response = await post('/administrator', { address, password }, baseUrl)
  return (await response.json()) as LoginResult
}

/** POST /api/v1/admin/setup/finish: ends setup; the code stops working. */
export async function finishSetup(baseUrl: string = DEFAULT_BASE_URL): Promise<void> {
  const response = await authorizedFetch(`${baseUrl}/api/v1/admin/setup/finish`, { method: 'POST' }, baseUrl)
  if (!response.ok) {
    await throwApiError(response)
  }
}
