/** Settings → Security → Sign-ins. */
import { render as rtlRender, screen, within } from '@testing-library/react'
import type { ReactElement } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { NotifyProvider } from '@eigenpost/ui/components/notice-host'
import type { MySignIn } from '@eigenpost/api/types'
import { SignInsSection } from '@/components/sign-ins-section'
import { listMySignIns } from '@/lib/api'

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return { ...actual, listMySignIns: vi.fn() }
})

function render(ui: ReactElement) {
  return rtlRender(ui, { wrapper: NotifyProvider })
}

function signIn(overrides: Partial<MySignIn> = {}): MySignIn {
  return {
    at: '2026-11-30T09:00:00Z',
    result: 'ok',
    clientAddress: '192.0.2.10',
    device: 'Firefox on Linux',
    current: false,
    ...overrides,
  }
}

beforeEach(() => {
  vi.mocked(listMySignIns).mockReset()
})

describe('SignInsSection', () => {
  it('lists sign-ins, marks this device and shows failures as badges', async () => {
    vi.mocked(listMySignIns).mockResolvedValue([
      signIn({ current: true, device: 'Firefox on Linux' }),
      signIn({ result: 'wrong_password', device: 'Chrome on Windows', clientAddress: '198.51.100.7' }),
      signIn({ result: 'two_factor_failed', device: '' }),
    ])
    render(<SignInsSection />)

    const rows = await screen.findAllByRole('listitem')
    expect(rows).toHaveLength(3)
    expect(within(rows[0]).getByText('Firefox on Linux')).toBeInTheDocument()
    expect(within(rows[0]).getByText('This device')).toBeInTheDocument()
    expect(within(rows[1]).getByText('Wrong password')).toBeInTheDocument()
    expect(within(rows[1]).getByText('198.51.100.7')).toBeInTheDocument()
    expect(within(rows[1]).queryByText('This device')).not.toBeInTheDocument()
    expect(within(rows[2]).getByText('Unknown device')).toBeInTheDocument()
    expect(within(rows[2]).getByText('Two-factor failed')).toBeInTheDocument()
  })
})
