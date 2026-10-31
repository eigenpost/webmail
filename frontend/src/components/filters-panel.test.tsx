import { render, screen, fireEvent, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { FiltersPanel } from '@/components/filters-panel'
import { ApiError } from '@/lib/api'
import type { UseSieveScriptsResult } from '@/hooks/use-sieve-scripts'

vi.mock('@/hooks/use-sieve-scripts', () => ({
  useSieveScripts: vi.fn(),
}))

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return {
    ...actual,
    getScript: vi.fn(),
  }
})

import { useSieveScripts } from '@/hooks/use-sieve-scripts'
import { getScript } from '@/lib/api'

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

describe('FiltersPanel', () => {
  beforeEach(() => {
    vi.mocked(getScript).mockReset()
    vi.mocked(getScript).mockResolvedValue({ name: 'placeholder', content: '', active: false })
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('lists scripts with an active badge for the currently-active one', () => {
    mockedUseSieveScripts.mockReturnValue(
      makeResult({
        scripts: [
          { name: 'a', active: true },
          { name: 'b', active: false },
        ],
      }),
    )

    render(<FiltersPanel accountId="test" open onOpenChange={vi.fn()} />)

    expect(screen.getByText('a')).toBeInTheDocument()
    expect(screen.getByText('b')).toBeInTheDocument()
    expect(screen.getByText('active')).toBeInTheDocument()
  })

  it('renders a distinct not-configured state', () => {
    mockedUseSieveScripts.mockReturnValue(makeResult({ status: 'not-configured', scripts: [] }))

    render(<FiltersPanel accountId="test" open onOpenChange={vi.fn()} />)

    expect(screen.getByText('Filters not configured')).toBeInTheDocument()
  })

  it('renders a distinct unsupported state', () => {
    mockedUseSieveScripts.mockReturnValue(makeResult({ status: 'unsupported', scripts: [] }))

    render(<FiltersPanel accountId="test" open onOpenChange={vi.fn()} />)

    expect(screen.getByText('Filters not supported')).toBeInTheDocument()
  })

  it('renders a distinct error state with the error message', () => {
    mockedUseSieveScripts.mockReturnValue(
      makeResult({
        status: 'error',
        error: new ApiError({ status: 502, code: 'imap_unavailable', message: 'server down' }),
      }),
    )

    render(<FiltersPanel accountId="test" open onOpenChange={vi.fn()} />)

    expect(screen.getByRole('alert')).toHaveTextContent('server down')
  })

  it('selecting a script from the list opens its editor', async () => {
    mockedUseSieveScripts.mockReturnValue(makeResult({ scripts: [{ name: 'a', active: false }] }))
    vi.mocked(getScript).mockResolvedValueOnce({ name: 'a', content: 'require ["fileinto"];', active: false })

    render(<FiltersPanel accountId="test" open onOpenChange={vi.fn()} />)

    fireEvent.click(screen.getByText('a'))

    await waitFor(() =>
      expect(document.querySelector('textarea')).toHaveValue('require ["fileinto"];'),
    )
  })

  it('creating a new script opens an empty editor bound to the typed name', () => {
    mockedUseSieveScripts.mockReturnValue(makeResult({ scripts: [] }))

    render(<FiltersPanel accountId="test" open onOpenChange={vi.fn()} />)

    fireEvent.change(screen.getByLabelText('New script name'), { target: { value: 'my-new-script' } })
    fireEvent.click(screen.getByRole('button', { name: /new script/i }))

    expect(screen.getByText('my-new-script')).toBeInTheDocument()
    expect(document.querySelector('textarea')).toHaveValue('')
    expect(getScript).not.toHaveBeenCalled()
  })

  it('deleting the selected script calls remove() with its name', async () => {
    const remove = vi.fn().mockResolvedValue(undefined)
    mockedUseSieveScripts.mockReturnValue(makeResult({ scripts: [{ name: 'a', active: false }], remove }))
    vi.mocked(getScript).mockResolvedValueOnce({ name: 'a', content: 'x', active: false })

    render(<FiltersPanel accountId="test" open onOpenChange={vi.fn()} />)

    fireEvent.click(screen.getByText('a'))
    await waitFor(() => expect(document.querySelector('textarea')).toHaveValue('x'))

    fireEvent.click(screen.getByRole('button', { name: /delete/i }))
    fireEvent.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Delete' }))

    await waitFor(() => expect(remove).toHaveBeenCalledWith('a'))
  })

  it('activating the selected script calls activate() with its name', async () => {
    const activate = vi.fn().mockResolvedValue(undefined)
    mockedUseSieveScripts.mockReturnValue(makeResult({ scripts: [{ name: 'a', active: false }], activate }))
    vi.mocked(getScript).mockResolvedValueOnce({ name: 'a', content: 'x', active: false })

    render(<FiltersPanel accountId="test" open onOpenChange={vi.fn()} />)

    fireEvent.click(screen.getByText('a'))
    await waitFor(() => expect(document.querySelector('textarea')).toHaveValue('x'))

    fireEvent.click(screen.getByRole('button', { name: /activate/i }))

    await waitFor(() => expect(activate).toHaveBeenCalledWith('a'))
  })
})
