import { render, screen, fireEvent } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { FolderList } from '@/components/folder-list'
import { ApiError } from '@/lib/api'
import type { UseFoldersResult } from '@/hooks/use-folders'
import type { Folder } from '@/lib/api-types'

vi.mock('@/hooks/use-folders', () => ({
  useFolders: vi.fn(),
}))

import { useFolders } from '@/hooks/use-folders'

const mockedUseFolders = vi.mocked(useFolders)

const folders: Folder[] = [
  { name: 'INBOX', delimiter: '/', attributes: [], uidValidity: 1, exists: 5, unseen: 3 },
  { name: 'Sent', delimiter: '/', attributes: [], uidValidity: 1, exists: 2, unseen: 0 },
]

function makeResult(overrides: Partial<UseFoldersResult>): UseFoldersResult {
  return {
    data: null,
    error: null,
    loading: false,
    refetch: vi.fn(),
    ...overrides,
  }
}

describe('FolderList', () => {
  it('renders folder names and unseen-count badges from data', () => {
    mockedUseFolders.mockReturnValue(makeResult({ data: folders }))

    render(<FolderList accountId="test" selectedFolder={null} onSelectFolder={vi.fn()} />)

    expect(screen.getByText('INBOX')).toBeInTheDocument()
    expect(screen.getByText('Sent')).toBeInTheDocument()
    expect(screen.getByText('3')).toBeInTheDocument()
  })

  it('calls onSelectFolder with the folder name when clicked', () => {
    mockedUseFolders.mockReturnValue(makeResult({ data: folders }))
    const onSelectFolder = vi.fn()

    render(<FolderList accountId="test" selectedFolder={null} onSelectFolder={onSelectFolder} />)
    fireEvent.click(screen.getByText('INBOX'))

    expect(onSelectFolder).toHaveBeenCalledWith('INBOX')
  })

  it('highlights the selected folder', () => {
    mockedUseFolders.mockReturnValue(makeResult({ data: folders }))

    render(<FolderList accountId="test" selectedFolder="Sent" onSelectFolder={vi.fn()} />)

    const sentButton = screen.getByText('Sent').closest('button')
    expect(sentButton).toHaveAttribute('aria-current', 'true')
  })

  it('renders a loading indicator', () => {
    mockedUseFolders.mockReturnValue(makeResult({ loading: true }))

    render(<FolderList accountId="test" selectedFolder={null} onSelectFolder={vi.fn()} />)

    expect(screen.getByRole('status')).toBeInTheDocument()
  })

  it('renders an empty state when there are zero folders', () => {
    mockedUseFolders.mockReturnValue(makeResult({ data: [] }))

    render(<FolderList accountId="test" selectedFolder={null} onSelectFolder={vi.fn()} />)

    expect(screen.getByText('No folders')).toBeInTheDocument()
  })

  it('renders a distinct message for imap_unavailable', () => {
    mockedUseFolders.mockReturnValue(
      makeResult({ error: new ApiError({ status: 502, code: 'imap_unavailable', message: 'x' }) }),
    )

    render(<FolderList accountId="test" selectedFolder={null} onSelectFolder={vi.fn()} />)

    expect(screen.getByText(/mail server unreachable/i)).toBeInTheDocument()
  })

  it('renders a distinct message for reauth_required', () => {
    mockedUseFolders.mockReturnValue(
      makeResult({ error: new ApiError({ status: 401, code: 'reauth_required', message: 'x' }) }),
    )

    render(<FolderList accountId="test" selectedFolder={null} onSelectFolder={vi.fn()} />)

    expect(screen.getByText(/sign in again/i)).toBeInTheDocument()
  })

  it('renders a generic fallback for unknown/other errors', () => {
    mockedUseFolders.mockReturnValue(makeResult({ error: new Error('boom') }))

    render(<FolderList accountId="test" selectedFolder={null} onSelectFolder={vi.fn()} />)

    expect(screen.getByText(/something went wrong/i)).toBeInTheDocument()
    expect(screen.queryByText(/mail server unreachable/i)).not.toBeInTheDocument()
    expect(screen.queryByText(/sign in again/i)).not.toBeInTheDocument()
  })
})
