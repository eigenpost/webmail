/**
 * The API client for tests: every call that goes to the server is a mock that never answers until a
 * test says what it answers, so a page only shows what the test gave it. Errors, types and the
 * client's own bookkeeping (tokens, hooks) stay real.
 *
 *   vi.mock('@eigenpost/api', () => import('@/test-api').then((m) => m.mockedApi()))
 */
import { vi } from 'vitest'

const AsyncFunction = (async () => {}).constructor

export async function mockedApi(): Promise<Record<string, unknown>> {
  const actual = await vi.importActual<Record<string, unknown>>('@eigenpost/api')
  const mocked: Record<string, unknown> = {}
  for (const [name, value] of Object.entries(actual)) {
    mocked[name] = value instanceof AsyncFunction ? vi.fn(() => new Promise(() => {})) : value
  }
  return mocked
}
