/** The notifier runs only while someone is signed in, once per person. */
import { render } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { Notifier } from '@/components/notifier'
import type { SessionContextValue } from '@/context/session-context'

const state = vi.hoisted(() => ({
  session: { status: 'unauthenticated' } as SessionContextValue['session'],
  mounted: [] as string[],
  unmounted: [] as string[],
}))

vi.mock('@/hooks/use-session', () => ({
  useSession: () => ({ session: state.session }),
}))

vi.mock('@/hooks/use-notifier', async () => {
  const { useEffect } = await import('react')
  return {
    useNotifier: (userId: string) => {
      useEffect(() => {
        state.mounted.push(userId)
        return () => {
          state.unmounted.push(userId)
        }
      }, [userId])
    },
  }
})

function signedIn(userId: string): SessionContextValue['session'] {
  return { status: 'authenticated', userId, isAdministrator: false, twoFactorEnabled: false }
}

describe('Notifier', () => {
  beforeEach(() => {
    state.session = { status: 'unauthenticated' }
    state.mounted = []
    state.unmounted = []
  })

  it('runs nothing while signed out', () => {
    render(<Notifier />)
    expect(state.mounted).toEqual([])
  })

  it('runs for the signed-in person and stops on sign-out', () => {
    state.session = signedIn('u1')
    const { rerender } = render(<Notifier />)
    expect(state.mounted).toEqual(['u1'])
    state.session = { status: 'unauthenticated' }
    rerender(<Notifier />)
    expect(state.unmounted).toEqual(['u1'])
  })

  it('starts afresh for another person', () => {
    state.session = signedIn('u1')
    const { rerender } = render(<Notifier />)
    state.session = signedIn('u2')
    rerender(<Notifier />)
    expect(state.unmounted).toEqual(['u1'])
    expect(state.mounted).toEqual(['u1', 'u2'])
  })
})
