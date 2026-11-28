// Web Push keys and devices.
import type { PushDevice, PushKey } from '@/lib/api-types'
import { DEFAULT_BASE_URL, authorizedFetch, throwApiError } from './core'

/** GET /api/v1/push/key: the key browsers subscribe with, or `enabled: false` when push is off here. */
export async function getPushKey(baseUrl: string = DEFAULT_BASE_URL): Promise<PushKey> {
  const response = await authorizedFetch(`${baseUrl}/api/v1/push/key`, {}, baseUrl)
  if (!response.ok) await throwApiError(response)
  return (await response.json()) as PushKey
}

/** PUT /api/v1/push/devices: registers this browser's subscription with the current session. Throws
 * `ApiError` 400 `push_endpoint_refused` or `invalid_request`, or 409 `push_disabled`. */
export async function putPushDevice(device: PushDevice, baseUrl: string = DEFAULT_BASE_URL): Promise<void> {
  const response = await authorizedFetch(
    `${baseUrl}/api/v1/push/devices`,
    { method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(device) },
    baseUrl,
  )
  if (!response.ok) await throwApiError(response)
}

/** DELETE /api/v1/push/devices; an endpoint the server doesn't know is also a success. */
export async function deletePushDevice(endpoint: string, baseUrl: string = DEFAULT_BASE_URL): Promise<void> {
  const response = await authorizedFetch(
    `${baseUrl}/api/v1/push/devices`,
    { method: 'DELETE', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ endpoint }) },
    baseUrl,
  )
  if (!response.ok) await throwApiError(response)
}
