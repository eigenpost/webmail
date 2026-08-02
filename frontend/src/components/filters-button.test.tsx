import { render, screen, fireEvent } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { FiltersButton } from '@/components/filters-button'
import { SidebarProvider } from '@/components/ui/sidebar'
import type { UseSieveScriptsResult } from '@/hooks/use-sieve-scripts'
import type { FiltersPanelProps } from '@/components/filters-panel'

// FiltersButton's trigger is a SidebarMenuButton, which requires the sidebar
// context it gets from app-sidebar.tsx in the real app.
function renderFiltersButton(accountId: string) {
  return render(
    <SidebarProvider>
      <FiltersButton accountId={accountId} />
    </SidebarProvider>,
  )
}

vi.mock('@/hooks/use-sieve-scripts', () => ({
  useSieveScripts: vi.fn(),
}))

vi.mock('@/components/filters-panel', () => ({
  FiltersPanel: (props: FiltersPanelProps) => (
    <div data-testid="filters-panel" data-open={props.open} data-account-id={props.accountId}>
      <button type="button" onClick={() => props.onOpenChange(false)}>
        close-panel
      </button>
    </div>
  ),
}))

import { useSieveScripts } from '@/hooks/use-sieve-scripts'

const mockedUseSieveScripts = vi.mocked(useSieveScripts)

function makeResult(overrides: Partial<UseSieveScriptsResult>): UseSieveScriptsResult {
  return {
    scripts: [],
    status: 'ready',
    error: null,
    refresh: vi.fn(),
    save: vi.fn(),
    activate: vi.fn(),
    remove: vi.fn(),
    ...overrides,
  }
}

describe('FiltersButton', () => {
  it('renders a trigger button and passes accountId through, initially closed', () => {
    mockedUseSieveScripts.mockReturnValue(makeResult({}))

    renderFiltersButton('test')

    expect(screen.getByRole('button', { name: /filters/i })).toBeInTheDocument()
    expect(screen.getByTestId('filters-panel')).toHaveAttribute('data-open', 'false')
    expect(screen.getByTestId('filters-panel')).toHaveAttribute('data-account-id', 'test')
  })

  it('opens the panel when the trigger is clicked', () => {
    mockedUseSieveScripts.mockReturnValue(makeResult({}))

    renderFiltersButton('test')

    fireEvent.click(screen.getByRole('button', { name: /filters/i }))

    expect(screen.getByTestId('filters-panel')).toHaveAttribute('data-open', 'true')
  })

  it('closes the panel when onOpenChange(false) is invoked', () => {
    mockedUseSieveScripts.mockReturnValue(makeResult({}))

    renderFiltersButton('test')

    fireEvent.click(screen.getByRole('button', { name: /filters/i }))
    expect(screen.getByTestId('filters-panel')).toHaveAttribute('data-open', 'true')

    fireEvent.click(screen.getByText('close-panel'))
    expect(screen.getByTestId('filters-panel')).toHaveAttribute('data-open', 'false')
  })

  it('renders the trigger and panel for other statuses (e.g. ready, loading)', () => {
    mockedUseSieveScripts.mockReturnValue(makeResult({ status: 'loading' }))

    renderFiltersButton('test')

    expect(screen.getByRole('button', { name: /filters/i })).toBeInTheDocument()
  })

  it('is entirely absent from the DOM when status is not-configured', () => {
    mockedUseSieveScripts.mockReturnValue(makeResult({ status: 'not-configured' }))

    renderFiltersButton('test')

    expect(screen.queryByRole('button', { name: /filters/i })).not.toBeInTheDocument()
    expect(screen.queryByText(/filters/i)).not.toBeInTheDocument()
    expect(screen.queryByTestId('filters-panel')).not.toBeInTheDocument()
  })
})
