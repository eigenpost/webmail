import { render, screen, fireEvent, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { AppSidebar } from '@/components/app-sidebar'
import { SidebarProvider, SidebarTrigger } from '@/components/ui/sidebar'
import type { Folder } from '@/lib/api-types'
import { sidebarOpenFromCookie } from '@/lib/sidebar-state'
import sidebarSource from '@/components/ui/sidebar.tsx?raw'

// The account menu and the filters panel fetch their own data; neither is under test.
// The Filters entry is real (its script status is stubbed) so the sheet can close on it.
vi.mock('@/components/nav-user', () => ({ NavUser: () => <button type="button">Account</button> }))
vi.mock('@/hooks/use-sieve-scripts', () => ({ useSieveScripts: () => ({ status: 'ready' }) }))
vi.mock('@/components/filters-panel', () => ({
  FiltersPanel: ({ open }: { open: boolean }) => (open ? <div role="dialog" aria-label="Filters panel" /> : null),
}))

const f = (name: string, unseen: number, attributes: string[] = []): Folder => ({
  name,
  delimiter: '/',
  attributes,
  unseen,
  exists: 10,
  uidValidity: 1,
  uidNext: 1,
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

// What the sidebar shows for `folders` ("Bulk" is \Junk, so it shows as Spam, specs/023).
const shownNames = ['Inbox', 'Archive', 'Spam', 'Trash', 'Sent', 'Drafts', 'Projects']

// Mirrors App.tsx: the provider's initial state comes from the cookie, and on phones
// the list header carries the menu button.
function renderSidebar({ menu = false, onSelectFolder = vi.fn(), onCompose = vi.fn() } = {}) {
  return render(
    <SidebarProvider defaultOpen={sidebarOpenFromCookie()}>
      <AppSidebar
        accountId="acct-1"
        folders={folders}
        foldersLoading={false}
        foldersError={null}
        selectedFolder="INBOX"
        onSelectFolder={onSelectFolder}
        onCompose={onCompose}
      />
      {menu && <SidebarTrigger aria-label="Menu" />}
    </SidebarProvider>,
  )
}

function folderList() {
  return within(screen.getByRole('list', { name: 'Folders' }))
}

const realMatchMedia = window.matchMedia

/** Sets the viewport width for both `innerWidth` and `matchMedia` width queries. */
function setWidth(width: number) {
  Object.defineProperty(window, 'innerWidth', { configurable: true, writable: true, value: width })
  window.matchMedia = (query: string) => {
    const max = /max-width:\s*(\d+)px/.exec(query)
    const min = /min-width:\s*(\d+)px/.exec(query)
    const matches = (!max || width <= Number(max[1])) && (!min || width >= Number(min[1]))
    return {
      matches,
      media: query,
      onchange: null,
      addListener: () => {},
      removeListener: () => {},
      addEventListener: () => {},
      removeEventListener: () => {},
      dispatchEvent: () => false,
    } as unknown as MediaQueryList
  }
}

function sheet() {
  return screen.queryByRole('dialog', { name: 'Sidebar' })
}

afterEach(() => {
  document.cookie = 'sidebar_state=; path=/; max-age=0'
  Object.defineProperty(window, 'innerWidth', { configurable: true, writable: true, value: 1024 })
  window.matchMedia = realMatchMedia
})

describe('AppSidebar', () => {
  it('starts collapsed: no folder names, unread badges on Inbox and own folders', () => {
    renderSidebar()

    const list = folderList()
    for (const name of shownNames) {
      expect(list.queryAllByText(name)).toHaveLength(0)
    }
    expect(list.getByText('5')).toBeInTheDocument()
    expect(list.getByText('3')).toBeInTheDocument()
    for (const hidden of ['2', '22', '7', '1', '4']) {
      expect(list.queryByText(hidden)).not.toBeInTheDocument()
    }
    expect(screen.getByRole('button', { name: 'Inbox, 5 unread' })).toBeInTheDocument()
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
    for (const name of shownNames) {
      expect(list.getAllByText(name).length).toBeGreaterThan(0)
    }
    expect(list.getByText('5')).toBeInTheDocument()
    expect(list.getByText('3')).toBeInTheDocument()
    for (const hidden of ['2', '22', '7', '1', '4']) {
      expect(list.queryByText(hidden)).not.toBeInTheDocument()
    }
    expect(screen.getByRole('button', { name: 'Inbox, 5 unread' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Projects, 3 unread' })).toBeInTheDocument()
    // Drafts shows how many there are, not unread (spec 021, owner).
    expect(list.getByText('10')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Drafts, 10 drafts' })).toBeInTheDocument()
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
    expect(folderList().getByText('Inbox')).toBeInTheDocument()

    fireEvent.keyDown(window, { key: 'b', metaKey: true })
    expect(screen.getByRole('button', { name: 'Expand sidebar' })).toHaveAttribute('aria-expanded', 'false')
    expect(folderList().queryByText('Inbox')).not.toBeInTheDocument()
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
    expect(folderList().getByText('Inbox')).toBeInTheDocument()
  })

  it('starts collapsed when the cookie is malformed', () => {
    document.cookie = 'sidebar_state=yes; path=/'
    renderSidebar()

    expect(screen.getByRole('button', { name: 'Expand sidebar' })).toBeInTheDocument()
    expect(folderList().queryByText('Inbox')).not.toBeInTheDocument()
  })

  describe('below 768 px', () => {
    it('Menu opens the sheet with folder names, Compose, Filters and the account menu', () => {
      setWidth(500)
      renderSidebar({ menu: true })

      expect(sheet()).not.toBeInTheDocument()
      expect(screen.queryByRole('list', { name: 'Folders' })).not.toBeInTheDocument()

      fireEvent.click(screen.getByRole('button', { name: 'Menu' }))

      const panel = within(screen.getByRole('dialog', { name: 'Sidebar' }))
      const list = within(panel.getByRole('list', { name: 'Folders' }))
      for (const name of shownNames) {
        expect(list.getAllByText(name).length).toBeGreaterThan(0)
      }
      expect(panel.getByRole('button', { name: 'Compose' })).toBeInTheDocument()
      expect(panel.getByRole('button', { name: 'Filters' })).toBeInTheDocument()
      expect(panel.getByRole('button', { name: 'Account' })).toBeInTheDocument()
      expect(panel.queryByRole('button', { name: /sidebar/i })).not.toBeInTheDocument()
    })

    it('choosing a folder closes the sheet', () => {
      setWidth(500)
      const onSelectFolder = vi.fn()
      renderSidebar({ menu: true, onSelectFolder })

      fireEvent.click(screen.getByRole('button', { name: 'Menu' }))
      fireEvent.click(screen.getByRole('button', { name: 'Projects, 3 unread' }))

      expect(onSelectFolder).toHaveBeenCalledWith('Projects')
      expect(sheet()).not.toBeInTheDocument()
    })

    it('Compose closes the sheet', () => {
      setWidth(500)
      const onCompose = vi.fn()
      renderSidebar({ menu: true, onCompose })

      fireEvent.click(screen.getByRole('button', { name: 'Menu' }))
      fireEvent.click(screen.getByRole('button', { name: 'Compose' }))

      expect(onCompose).toHaveBeenCalledOnce()
      expect(sheet()).not.toBeInTheDocument()
    })

    it('Filters closes the sheet and the filters panel stays open', () => {
      setWidth(500)
      renderSidebar({ menu: true })

      fireEvent.click(screen.getByRole('button', { name: 'Menu' }))
      fireEvent.click(screen.getByRole('button', { name: 'Filters' }))

      expect(sheet()).not.toBeInTheDocument()
      expect(screen.getByRole('dialog', { name: 'Filters panel' })).toBeInTheDocument()
    })
  })

  it('keeps the icon rail on tablet (800 px), with no sheet', () => {
    setWidth(800)
    renderSidebar()

    expect(sheet()).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Expand sidebar' })).toBeInTheDocument()
    expect(folderList().queryByText('Inbox')).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Inbox, 5 unread' })).toBeInTheDocument()
  })

  it('starts expanded on desktop (1280 px) without a cookie, with no sheet', () => {
    setWidth(1280)
    renderSidebar()

    expect(sheet()).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Collapse sidebar' })).toHaveAttribute('aria-expanded', 'true')
    expect(folderList().getByText('Inbox')).toBeInTheDocument()
  })

  describe('collapses at once (spec 019 R16)', () => {
    /** A Tailwind transition of layout: `transition-all` or a property list naming one. */
    const LAYOUT_TRANSITION = /transition-(?:all|\[[^\]]*\b(?:width|height|left|right|margin|padding)\b[^\]]*\])/

    it('the sidebar primitive animates no width, position, margin or padding', () => {
      expect(sidebarSource).not.toMatch(LAYOUT_TRANSITION)
    })

    it('the rendered rail, its gap and its folder buttons have no layout transition', () => {
      setWidth(1280)
      const { container } = renderSidebar()

      const parts = container.querySelectorAll(
        '[data-slot="sidebar-gap"], [data-slot="sidebar-container"], [data-sidebar="menu-button"], [data-sidebar="group-label"]',
      )
      expect(parts.length).toBeGreaterThan(2)
      for (const part of parts) expect(part.className).not.toMatch(LAYOUT_TRANSITION)
    })
  })
})
