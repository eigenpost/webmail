import { renderHook } from '@testing-library/react'
import type { ReactNode } from 'react'
import { describe, expect, it } from 'vitest'
import { NotifyProvider } from '@eigenpost/ui/components/notice-host'
import { useCopyTo } from '@/hooks/use-copy-to'
import type { Folder } from '@eigenpost/api/types'

function folder(name: string, attributes: string[] = []): Folder {
  return { name, delimiter: '/', attributes, uidValidity: 1, exists: 0, unseen: 0, uidNext: 1 }
}

function destinations(folders: Folder[], from = 'INBOX'): string[] {
  const { result } = renderHook(
    () => useCopyTo({ accountId: 'acc', folder: from, uid: 7, folders, icon: null }),
    { wrapper: ({ children }: { children: ReactNode }) => <NotifyProvider>{children}</NotifyProvider> },
  )
  const action = result.current
  if (action === null || action.kind !== 'folders') return []
  return action.destinations.map((destination) => destination.value)
}

describe('useCopyTo', () => {
  it('never offers Scheduled as a place to copy to', () => {
    const folders = [folder('INBOX'), folder('Scheduled'), folder('Projects'), folder('INBOX/Scheduled')]
    expect(destinations(folders)).toEqual(['Projects', 'INBOX/Scheduled'])
  })

  it('offers nothing when Scheduled is the only other folder', () => {
    const { result } = renderHook(
      () => useCopyTo({ accountId: 'acc', folder: 'INBOX', uid: 7, folders: [folder('INBOX'), folder('scheduled')], icon: null }),
      { wrapper: ({ children }: { children: ReactNode }) => <NotifyProvider>{children}</NotifyProvider> },
    )
    expect(result.current).toBeNull()
  })
})
