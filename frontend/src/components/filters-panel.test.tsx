import { act, render, screen, fireEvent, waitFor, within } from '@testing-library/react'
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
    getAutoReply: vi.fn(),
  }
})

import { useSieveScripts } from '@/hooks/use-sieve-scripts'
import { getAutoReply, getScript } from '@/lib/api'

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
    vi.mocked(getAutoReply).mockReset()
    vi.mocked(getAutoReply).mockResolvedValue({ available: true, dates: true, on: false, ended: false, scheduled: false, subject: '', body: '', days: 7 })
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

    render(<FiltersPanel accountId="test" />)

    expect(screen.getByText('a')).toBeInTheDocument()
    expect(screen.getByText('b')).toBeInTheDocument()
    expect(screen.getByText('active')).toBeInTheDocument()
  })

  describe('the auto-reply badge (specs/023)', () => {
    const scripts = [
      { name: 'a', active: true },
      { name: 'b', active: false },
    ]
    const on = { available: true, dates: true, on: true, ended: false, scheduled: false, subject: 'Away', body: 'Back soon', days: 7 } as const

    it('marks only the active script while the auto-reply is on', async () => {
      mockedUseSieveScripts.mockReturnValue(makeResult({ scripts }))
      vi.mocked(getAutoReply).mockResolvedValue(on)

      render(<FiltersPanel accountId="test" />)

      const badge = await screen.findByText('auto-reply')
      expect(badge.closest('button')).toHaveTextContent(/^aauto-replyactive$/)
      expect(screen.getAllByText('auto-reply')).toHaveLength(1)
    })

    it('the open editor of the active script carries it too', async () => {
      mockedUseSieveScripts.mockReturnValue(makeResult({ scripts }))
      vi.mocked(getAutoReply).mockResolvedValue(on)

      render(<FiltersPanel accountId="test" />)
      await screen.findByText('auto-reply')
      fireEvent.click(screen.getByText('a'))

      await waitFor(() => expect(screen.getAllByText('auto-reply')).toHaveLength(2))
    })

    it.each([
      ['off', { ...on, on: false }],
      ['ended', { ...on, ended: true, end: '2026-10-13' }],
      ['unavailable', { available: false as const }],
    ])('is not shown when %s', async (_name, value) => {
      mockedUseSieveScripts.mockReturnValue(makeResult({ scripts }))
      vi.mocked(getAutoReply).mockResolvedValue(value)

      render(<FiltersPanel accountId="test" />)

      await waitFor(() => expect(getAutoReply).toHaveBeenCalled())
      await act(async () => {})
      expect(screen.queryByText('auto-reply')).not.toBeInTheDocument()
    })
  })

  it('says the server has no filters when none is set up', () => {
    mockedUseSieveScripts.mockReturnValue(makeResult({ status: 'not-configured', scripts: [] }))

    render(<FiltersPanel accountId="test" />)

    expect(screen.getByText("This server doesn't offer filters.")).toBeInTheDocument()
  })

  it('says the server has no filters when it lacks them', () => {
    mockedUseSieveScripts.mockReturnValue(makeResult({ status: 'unsupported', scripts: [] }))

    render(<FiltersPanel accountId="test" />)

    expect(screen.getByText("This server doesn't offer filters.")).toBeInTheDocument()
  })

  it('renders a distinct error state with the error message', () => {
    mockedUseSieveScripts.mockReturnValue(
      makeResult({
        status: 'error',
        error: new ApiError({ status: 502, code: 'imap_unavailable', message: 'server down' }),
      }),
    )

    render(<FiltersPanel accountId="test" />)

    expect(screen.getByRole('alert')).toHaveTextContent('server down')
  })

  it('selecting a script from the list opens its editor', async () => {
    mockedUseSieveScripts.mockReturnValue(makeResult({ scripts: [{ name: 'a', active: false }] }))
    vi.mocked(getScript).mockResolvedValueOnce({ name: 'a', content: 'require ["fileinto"];', active: false })

    render(<FiltersPanel accountId="test" />)

    fireEvent.click(screen.getByText('a'))

    await waitFor(() =>
      expect(document.querySelector('textarea')).toHaveValue('require ["fileinto"];'),
    )
  })

  it('creating a new filter opens an empty editor bound to the typed name', () => {
    mockedUseSieveScripts.mockReturnValue(makeResult({ scripts: [] }))

    render(<FiltersPanel accountId="test" />)

    fireEvent.change(screen.getByLabelText('New filter name'), { target: { value: 'my-new-script' } })
    fireEvent.click(screen.getByRole('button', { name: 'New filter' }))

    expect(screen.getByText('my-new-script')).toBeInTheDocument()
    expect(document.querySelector('textarea')).toHaveValue('')
    expect(getScript).not.toHaveBeenCalled()
  })

  it('deleting the selected script calls remove() with its name', async () => {
    const remove = vi.fn().mockResolvedValue(undefined)
    mockedUseSieveScripts.mockReturnValue(makeResult({ scripts: [{ name: 'a', active: false }], remove }))
    vi.mocked(getScript).mockResolvedValueOnce({ name: 'a', content: 'x', active: false })

    render(<FiltersPanel accountId="test" />)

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

    render(<FiltersPanel accountId="test" />)

    fireEvent.click(screen.getByText('a'))
    await waitFor(() => expect(document.querySelector('textarea')).toHaveValue('x'))

    fireEvent.click(screen.getByRole('button', { name: /activate/i }))

    await waitFor(() => expect(activate).toHaveBeenCalledWith('a'))
  })
})
