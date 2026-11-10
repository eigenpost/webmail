import { describe, expect, it } from 'vitest'
import type { ComposeInitialValues } from '@/components/compose-view'
import { sameOpener } from '@/lib/compose-opener'

const message = { folder: 'INBOX', uid: 7, uidValidity: 1 }

function opened(openedAs: ComposeInitialValues['openedAs'], uid = 7): ComposeInitialValues {
  return {
    openedAs,
    origin: { ...message, uid, action: openedAs === 'reply' || openedAs === 'replyAll' ? 'reply' : 'forward' },
  }
}

describe('sameOpener', () => {
  const sessions = [
    { id: 1, initialValues: opened('reply') },
    { id: 2, initialValues: opened('forward') },
    { id: 3, initialValues: undefined },
  ]

  it('finds the compose the same button on the same message opened', () => {
    expect(sameOpener(sessions, opened('reply'))?.id).toBe(1)
    expect(sameOpener(sessions, opened('forward'))?.id).toBe(2)
  })

  it('lets another kind, or another message, open its own', () => {
    expect(sameOpener(sessions, opened('replyAll'))).toBeUndefined()
    expect(sameOpener(sessions, opened('forwardAttachment'))).toBeUndefined()
    expect(sameOpener(sessions, opened('reply', 8))).toBeUndefined()
  })

  it('never matches New message', () => {
    expect(sameOpener(sessions, undefined)).toBeUndefined()
    expect(sameOpener(sessions, {})).toBeUndefined()
  })
})
