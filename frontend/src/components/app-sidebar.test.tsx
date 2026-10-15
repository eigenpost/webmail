import { render, screen, fireEvent, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { AppSidebar } from '@/components/app-sidebar'
import { SidebarProvider } from '@/components/ui/sidebar'
import type { Folder } from '@/lib/api-types'
import { sidebarOpenFromCookie } from '@/lib/sidebar-state'

// The account menu and the filters entry fetch their own data; neither is under test.
vi.mock('@/components/nav-user', () => ({ NavUser: () => null }))
vi.mock('@/components/filters-button', () => ({ FiltersButton: () => null }))

const f = (name: string, unseen: number, attributes: string[] = []): Folder => ({
  name,
  delimiter: '/',
  attributes,
  unseen,
  exists: 10,
  uidValidity: 1,
})

const folders: Folder[] = [
  f('INBOX', 5),
  f('Archive', 2),
  f('Junk', 22),
  f('Trash', 7),
  f('Sent', 1),
  f('Drafts', 1),
  f('Bulk', 4, ['\\Junk']),
  f('Projects', 3),
]

// Mirrors App.tsx: the provider's initial state comes from the cookie.
function renderSidebar() {
  return render(
    <SidebarProvider defaultOpen={sidebarOpenFromCookie()}>
      <AppSidebar
        accountId="acct-1"
        folders={folders}
        foldersLoading={false}
        foldersError={null}
        selectedFolder="INBOX"
        onSelectFolder={vi.fn()}
        onCompose={vi.fn()}
      />
    </SidebarProvider>,
  )
}

function folderList() {
  return within(screen.getByRole('list', { name: 'Folders' }))
}

function setWidth(width: number) {
  Object.defineProperty(window, 'innerWidth', { configurable: true, writable: true, value: width })
}

afterEach(() => {
  document.cookie = 'sidebar_state=; path=/; max-age=0'
  setWidth(1024)
})

describe('AppSidebar', () => {
  it('starts collapsed: no folder names, unread badges on INBOX and own folders', () => {
    renderSidebar()

    const list = folderList()
    for (const folder of folders) {
      expect(list.queryByText(folder.name)).not.toBeInTheDocument()
    }
    expect(list.getByText('5')).toBeInTheDocument()
    expect(list.getByText('3')).toBeInTheDocument()
    for (const hidden of ['2', '22', '7', '1', '4']) {
      expect(list.queryByText(hidden)).not.toBeInTheDocument()
    }
    expect(screen.getByRole('button', { name: 'INBOX, 5 unread' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Sent' })).toBeInTheDocument()
  })

  it('shows a folder name as a tooltip when collapsed', async () => {
    const user = userEvent.setup()
    renderSidebar()

    await user.hover(screen.getByRole('button', { name: 'Projects, 3 unread' }))

    expect(await screen.findByText('Projects', {}, { timeout: 2000 })).toBeInTheDocument()
  })

  it('names the trigger by what it does and reports aria-expanded', () => {
    renderSidebar()

    const expand = screen.getByRole('button', { name: 'Expand sidebar' })
    expect(expand).toHaveAttribute('aria-expanded', 'false')

    fireEvent.click(expand)

    const collapse = screen.getByRole('button', { name: 'Collapse sidebar' })
    expect(collapse).toHaveAttribute('aria-expanded', 'true')
    expect(screen.queryByRole('button', { name: 'Expand sidebar' })).not.toBeInTheDocument()
  })

  it('expanded by the button: each folder named, unread counts by the same rules', () => {
    renderSidebar()
    fireEvent.click(screen.getByRole('button', { name: 'Expand sidebar' }))

    const list = folderList()
    for (const folder of folders) {
      expect(list.getByText(folder.name)).toBeInTheDocument()
    }
    expect(list.getByText('5')).toBeInTheDocument()
    expect(list.getByText('3')).toBeInTheDocument()
    for (const hidden of ['2', '22', '7', '1', '4']) {
      expect(list.queryByText(hidden)).not.toBeInTheDocument()
    }
    expect(screen.getByRole('button', { name: 'INBOX, 5 unread' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Projects, 3 unread' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Drafts' })).toBeInTheDocument()
  })

  it('caps an expanded count at 99+', () => {
    folders.push(f('Lists', 120))
    try {
      renderSidebar()
      fireEvent.click(screen.getByRole('button', { name: 'Expand sidebar' }))

      expect(folderList().getByText('99+')).toBeInTheDocument()
    } finally {
      folders.pop()
    }
  })

  it('toggles with Ctrl+B and Cmd+B', () => {
    renderSidebar()

    fireEvent.keyDown(window, { key: 'b', ctrlKey: true })
    expect(screen.getByRole('button', { name: 'Collapse sidebar' })).toHaveAttribute('aria-expanded', 'true')
    expect(folderList().getByText('INBOX')).toBeInTheDocument()

    fireEvent.keyDown(window, { key: 'b', metaKey: true })
    expect(screen.getByRole('button', { name: 'Expand sidebar' })).toHaveAttribute('aria-expanded', 'false')
    expect(folderList().queryByText('INBOX')).not.toBeInTheDocument()
  })

  it('writes the state to the sidebar_state cookie on toggle', () => {
    renderSidebar()

    fireEvent.click(screen.getByRole('button', { name: 'Expand sidebar' }))
    expect(sidebarOpenFromCookie()).toBe(true)

    fireEvent.click(screen.getByRole('button', { name: 'Collapse sidebar' }))
    expect(sidebarOpenFromCookie()).toBe(false)
  })

  it('starts expanded when the cookie says so', () => {
    document.cookie = 'sidebar_state=true; path=/'
    renderSidebar()

    expect(screen.getByRole('button', { name: 'Collapse sidebar' })).toHaveAttribute('aria-expanded', 'true')
    expect(folderList().getByText('INBOX')).toBeInTheDocument()
  })

  it('starts collapsed when the cookie is malformed', () => {
    document.cookie = 'sidebar_state=yes; path=/'
    renderSidebar()

    expect(screen.getByRole('button', { name: 'Expand sidebar' })).toBeInTheDocument()
    expect(folderList().queryByText('INBOX')).not.toBeInTheDocument()
  })

  it('stays the permanent icon rail on mobile, with no toggle', () => {
    setWidth(500)
    document.cookie = 'sidebar_state=true; path=/'
    renderSidebar()

    expect(screen.queryByRole('button', { name: /sidebar/i })).not.toBeInTheDocument()
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    expect(folderList().queryByText('INBOX')).not.toBeInTheDocument()
    expect(folderList().getByText('5')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'INBOX, 5 unread' })).toBeInTheDocument()
  })
})
