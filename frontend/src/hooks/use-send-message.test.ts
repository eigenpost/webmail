import { act, renderHook } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { useSendMessage } from '@/hooks/use-send-message'
import type { OutgoingComposeMessage } from '@/lib/api'
import type { SendMessageResponse } from '@eigenpost/api/types'

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return {
    ...actual,
    sendMessage: vi.fn(),
  }
})

import { ApiError, sendMessage } from '@/lib/api'

const message: OutgoingComposeMessage = {
  from: 'me@example.com',
  to: ['you@example.com'],
  subject: 'Hi',
  textBody: 'Hello',
}

describe('useSendMessage', () => {
  beforeEach(() => {
    vi.mocked(sendMessage).mockReset()
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('starts idle', () => {
    const { result } = renderHook(() => useSendMessage('test'))

    expect(result.current.status).toBe('idle')
    expect(result.current.result).toBeNull()
    expect(result.current.error).toBeNull()
  })

  it('transitions idle -> sending -> sent on success', async () => {
    let resolveSend!: (value: SendMessageResponse) => void
    vi.mocked(sendMessage).mockReturnValueOnce(
      new Promise((resolve) => {
        resolveSend = resolve
      }),
    )

    const { result } = renderHook(() => useSendMessage('test'))

    let sendPromise!: Promise<void>
    act(() => {
      sendPromise = result.current.send(message)
    })

    expect(result.current.status).toBe('sending')

    resolveSend({
      accepted: ['you@example.com'],
      rejected: {},
      messageId: '<abc@example.com>',
      sentCopy: 'saved',
      draftRemoved: null,
    })
    await act(async () => {
      await sendPromise
    })

    expect(result.current.status).toBe('sent')
    expect(result.current.result).toEqual({
      accepted: ['you@example.com'],
      rejected: {},
      messageId: '<abc@example.com>',
      sentCopy: 'saved',
      draftRemoved: null,
    })
    expect(result.current.error).toBeNull()
    expect(sendMessage).toHaveBeenCalledWith('test', message)
  })

  it('transitions idle -> sending -> error on a thrown ApiError', async () => {
    vi.mocked(sendMessage).mockRejectedValueOnce(
      new ApiError({ status: 502, code: 'imap_unavailable', message: 'unreachable' }),
    )

    const { result } = renderHook(() => useSendMessage('test'))

    await act(async () => {
      await result.current.send(message)
    })

    expect(result.current.status).toBe('error')
    expect(result.current.error).toBeInstanceOf(ApiError)
    expect(result.current.error?.code).toBe('imap_unavailable')
    expect(result.current.result).toBeNull()
  })

  it('lands in sent status (not error) when the response has a non-empty rejected map', async () => {
    vi.mocked(sendMessage).mockResolvedValueOnce({
      accepted: ['ok@example.com'],
      rejected: { 'bad@example.com': 'mailbox unavailable' },
      messageId: '<abc@example.com>',
      sentCopy: 'saved',
      draftRemoved: null,
    })

    const { result } = renderHook(() => useSendMessage('test'))

    await act(async () => {
      await result.current.send(message)
    })

    expect(result.current.status).toBe('sent')
    expect(result.current.error).toBeNull()
    expect(result.current.result?.rejected).toEqual({ 'bad@example.com': 'mailbox unavailable' })
  })

  it('reset() returns to the initial idle state', async () => {
    vi.mocked(sendMessage).mockRejectedValueOnce(
      new ApiError({ status: 409, code: 'reauth_required', message: 'please sign in again' }),
    )

    const { result } = renderHook(() => useSendMessage('test'))

    await act(async () => {
      await result.current.send(message)
    })
    expect(result.current.status).toBe('error')

    act(() => {
      result.current.reset()
    })

    expect(result.current.status).toBe('idle')
    expect(result.current.result).toBeNull()
    expect(result.current.error).toBeNull()
  })
})
