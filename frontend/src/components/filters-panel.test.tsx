import { act, render, screen, fireEvent, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { FiltersPanel } from '@/components/filters-panel'
import { ApiError } from '@/lib/api'
import type { FiltersResponse, Folder, Rule } from '@eigenpost/api/types'
import type { UseFiltersResult } from '@/hooks/use-filters'
import type { UseFoldersResult } from '@/hooks/use-folders'
import type { UseSieveScriptsResult } from '@/hooks/use-sieve-scripts'

vi.mock('@/hooks/use-sieve-scripts', () => ({
  useSieveScripts: vi.fn(),
}))

vi.mock('@/hooks/use-filters', () => ({
  useFilters: vi.fn(),
}))

vi.mock('@/hooks/use-folders', () => ({
  useFolders: vi.fn(),
}))

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return {
    ...actual,
    getScript: vi.fn(),
    getAutoReply: vi.fn(),
  }
})

import { useFilters } from '@/hooks/use-filters'
import { useFolders } from '@/hooks/use-folders'
import { useSieveScripts } from '@/hooks/use-sieve-scripts'
import { getAutoReply, getScript } from '@/lib/api'

const mockedUseSieveScripts = vi.mocked(useSieveScripts)
const mockedUseFilters = vi.mocked(useFilters)

function folder(name: string): Folder {
  return { name, delimiter: '/', attributes: [], uidValidity: 1, exists: 0, unseen: 0, uidNext: 0 }
}

const news: Rule = {
  id: 'r1',
  name: '',
  on: true,
  match: 'all',
  conditions: [{ field: 'from', op: 'contains', value: 'news@example.com' }],
  actions: [{ type: 'move', folder: 'News' }],
}
const gone: Rule = {
  id: 'r2',
  name: 'Old',
  on: true,
  match: 'all',
  conditions: [{ field: 'subject', op: 'is', value: 'x' }],
  actions: [{ type: 'move', folder: 'Gone' }],
}

function scriptsResult(overrides: Partial<UseSieveScriptsResult>): UseSieveScriptsResult {
  return {
    scripts: [],
    status: 'ready',
    error: null,
    refresh: vi.fn().mockResolvedValue(undefined),
    save: vi.fn(),
    activate: vi.fn(),
    remove: vi.fn(),
    ...overrides,
  }
}

function filtersResult(data: Partial<FiltersResponse> | null, overrides: Partial<UseFiltersResult> = {}): UseFiltersResult {
  return {
    data:
      data === null
        ? null
        : { rules: [], extensions: { mailbox: true, imap4flags: true, copy: true }, active: true, otherActive: null, ...data },
    status: data === null ? 'loading' : 'ready',
    error: null,
    refetch: vi.fn(),
    save: vi.fn().mockResolvedValue(undefined),
    activate: vi.fn().mockResolvedValue(undefined),
    ...overrides,
  }
}

describe('FiltersPanel', () => {
  beforeEach(() => {
    vi.mocked(getScript).mockReset()
    vi.mocked(getScript).mockResolvedValue({ name: 'placeholder', content: '', active: false })
    vi.mocked(getAutoReply).mockReset()
    vi.mocked(getAutoReply).mockResolvedValue({ available: true, dates: true, on: false, ended: false, scheduled: false, subject: '', body: '', days: 7 })
    vi.mocked(useFolders).mockReturnValue({ data: [folder('INBOX'), folder('News')] } as UseFoldersResult)
    mockedUseFilters.mockReturnValue(filtersResult({}))
    mockedUseSieveScripts.mockReturnValue(scriptsResult({}))
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  describe('the rules', () => {
    it('lists each rule as a sentence, marking a folder that no longer exists', () => {
      mockedUseFilters.mockReturnValue(filtersResult({ rules: [news, gone] }))

      render(<FiltersPanel accountId="test" />)

      expect(screen.getByText('When From contains “news@example.com”, move to News')).toBeInTheDocument()
      expect(screen.getByText('Old')).toBeInTheDocument()
      expect(screen.getAllByText('Folder missing')).toHaveLength(1)
    })

    it('shows one line and New filter when there are none', () => {
      render(<FiltersPanel accountId="test" />)

      expect(screen.getByText('No filters yet.')).toBeInTheDocument()
      expect(screen.getByRole('button', { name: 'New filter' })).toBeInTheDocument()
    })

    it('turning a rule off saves it off', async () => {
      const filters = filtersResult({ rules: [news, gone] })
      mockedUseFilters.mockReturnValue(filters)

      render(<FiltersPanel accountId="test" />)
      fireEvent.click(screen.getAllByRole('switch')[0])

      await waitFor(() => expect(filters.save).toHaveBeenCalledWith([{ ...news, on: false }, gone]))
    })

    it('Move down saves the new order', async () => {
      const filters = filtersResult({ rules: [news, gone] })
      mockedUseFilters.mockReturnValue(filters)

      render(<FiltersPanel accountId="test" />)
      fireEvent.click(screen.getAllByRole('button', { name: 'Move down' })[0])

      await waitFor(() => expect(filters.save).toHaveBeenCalledWith([gone, news]))
    })

    it('Move up saves the new order; the ends have nowhere to go', async () => {
      const filters = filtersResult({ rules: [news, gone] })
      mockedUseFilters.mockReturnValue(filters)

      render(<FiltersPanel accountId="test" />)
      const ups = screen.getAllByRole('button', { name: 'Move up' })
      const downs = screen.getAllByRole('button', { name: 'Move down' })
      expect(ups[0]).toBeDisabled()
      expect(downs[1]).toBeDisabled()
      fireEvent.click(ups[1])

      await waitFor(() => expect(filters.save).toHaveBeenCalledWith([gone, news]))
    })

    it('Edit opens the form with the rule, and saving replaces it in place', async () => {
      const filters = filtersResult({ rules: [news, gone] })
      mockedUseFilters.mockReturnValue(filters)

      render(<FiltersPanel accountId="test" />)
      fireEvent.click(screen.getAllByRole('button', { name: 'Filter actions' })[1])
      fireEvent.click(await screen.findByRole('menuitem', { name: 'Edit' }))

      const dialog = await screen.findByRole('dialog', { name: 'Edit filter' })
      const name = within(dialog).getByRole('textbox', { name: 'Name' })
      expect(name).toHaveValue('Old')
      expect(within(dialog).getByRole('textbox', { name: 'Value' })).toHaveValue('x')
      fireEvent.change(name, { target: { value: 'Older' } })
      fireEvent.click(within(dialog).getByRole('button', { name: 'Save' }))

      await waitFor(() => expect(filters.save).toHaveBeenCalledWith([news, { ...gone, name: 'Older' }]))
    })

    it('clicking a rule opens it for editing', async () => {
      mockedUseFilters.mockReturnValue(filtersResult({ rules: [news] }))

      render(<FiltersPanel accountId="test" />)
      fireEvent.click(screen.getByText('When From contains “news@example.com”, move to News'))

      const dialog = await screen.findByRole('dialog', { name: 'Edit filter' })
      expect(within(dialog).getByRole('textbox', { name: 'Value' })).toHaveValue('news@example.com')
    })

    it('New filter saves the rule after the others', async () => {
      const user = userEvent.setup()
      const filters = filtersResult({ rules: [news] })
      mockedUseFilters.mockReturnValue(filters)

      render(<FiltersPanel accountId="test" />)
      await user.click(screen.getByRole('button', { name: 'New filter' }))
      const dialog = await screen.findByRole('dialog', { name: 'New filter' })
      await user.type(within(dialog).getByRole('textbox', { name: 'Value' }), 'bob@example.org')
      await user.click(within(dialog).getByRole('button', { name: 'Add action' }))
      await user.click(within(dialog).getByRole('combobox', { name: 'Folder' }))
      await user.click(await screen.findByRole('option', { name: 'News' }))
      await user.click(within(dialog).getByRole('button', { name: 'Save' }))

      await waitFor(() =>
        expect(filters.save).toHaveBeenCalledWith([
          news,
          {
            id: expect.any(String),
            name: '',
            on: true,
            match: 'all',
            conditions: [{ field: 'from', op: 'contains', value: 'bob@example.org' }],
            actions: [{ type: 'move', folder: 'News' }],
          },
        ]),
      )
    })

    it('Delete asks first, then saves the rules without it', async () => {
      const filters = filtersResult({ rules: [news, gone] })
      mockedUseFilters.mockReturnValue(filters)

      render(<FiltersPanel accountId="test" />)
      fireEvent.click(screen.getAllByRole('button', { name: 'Filter actions' })[1])
      fireEvent.click(await screen.findByRole('menuitem', { name: 'Delete…' }))

      const dialog = await screen.findByRole('alertdialog', { name: 'Delete Old?' })
      expect(filters.save).not.toHaveBeenCalled()
      fireEvent.click(within(dialog).getByRole('button', { name: 'Delete' }))

      await waitFor(() => expect(filters.save).toHaveBeenCalledWith([news]))
    })

    it("says when another script runs instead, and Use Eigenpost's filters activates Eigenpost's", async () => {
      const filters = filtersResult({ rules: [news], active: false, otherActive: 'other' })
      mockedUseFilters.mockReturnValue(filters)

      render(<FiltersPanel accountId="test" />)

      expect(screen.getByRole('alert')).toHaveTextContent("Eigenpost's filters aren't running: other is active")
      fireEvent.click(screen.getByRole('button', { name: "Use Eigenpost's filters" }))

      await waitFor(() => expect(filters.activate).toHaveBeenCalled())
    })
  })

  describe('other filter scripts', () => {
    it("lists the other scripts, without Eigenpost's own, with an active badge", () => {
      mockedUseSieveScripts.mockReturnValue(
        scriptsResult({
          scripts: [
            { name: 'a', active: true },
            { name: 'b', active: false },
            { name: 'imapio', active: false },
            { name: 'mine', active: false, imapio: true },
          ],
        }),
      )

      render(<FiltersPanel accountId="test" />)

      expect(screen.getByRole('heading', { name: 'Other filter scripts' })).toBeInTheDocument()
      expect(screen.getByText('a')).toBeInTheDocument()
      expect(screen.getByText('b')).toBeInTheDocument()
      expect(screen.queryByText('imapio')).not.toBeInTheDocument()
      expect(screen.queryByText('mine')).not.toBeInTheDocument()
      expect(screen.getByText('active')).toBeInTheDocument()
    })

    it('is not shown when there are none', () => {
      mockedUseSieveScripts.mockReturnValue(scriptsResult({ scripts: [{ name: 'imapio', active: true, imapio: true }] }))

      render(<FiltersPanel accountId="test" />)

      expect(screen.queryByText('Other filter scripts')).not.toBeInTheDocument()
    })

    it('View shows the script read-only', async () => {
      mockedUseSieveScripts.mockReturnValue(scriptsResult({ scripts: [{ name: 'a', active: false }] }))
      vi.mocked(getScript).mockResolvedValueOnce({ name: 'a', content: 'require ["fileinto"];', active: false })

      render(<FiltersPanel accountId="test" />)
      fireEvent.click(screen.getByRole('button', { name: 'View' }))

      const text = await screen.findByRole('textbox')
      expect(text).toHaveValue('require ["fileinto"];')
      expect(text).toHaveAttribute('readonly')
    })

    it('Make active calls activate() with its name', async () => {
      const activate = vi.fn().mockResolvedValue(undefined)
      mockedUseSieveScripts.mockReturnValue(scriptsResult({ scripts: [{ name: 'a', active: false }], activate }))

      render(<FiltersPanel accountId="test" />)
      fireEvent.click(screen.getByRole('button', { name: 'Make active' }))

      await waitFor(() => expect(activate).toHaveBeenCalledWith('a'))
    })

    it('Delete asks first: "Delete <name>?", and Cancel deletes nothing', async () => {
      const remove = vi.fn().mockResolvedValue(undefined)
      mockedUseSieveScripts.mockReturnValue(scriptsResult({ scripts: [{ name: 'vacation', active: false }], remove }))

      render(<FiltersPanel accountId="test" />)
      fireEvent.click(screen.getByRole('button', { name: 'Delete…' }))

      const dialog = await screen.findByRole('alertdialog', { name: 'Delete vacation?' })
      fireEvent.click(within(dialog).getByRole('button', { name: 'Cancel' }))
      await waitFor(() => expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument())
      expect(remove).not.toHaveBeenCalled()

      fireEvent.click(screen.getByRole('button', { name: 'Delete…' }))
      fireEvent.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Delete' }))
      await waitFor(() => expect(remove).toHaveBeenCalledWith('vacation'))
    })

    it('Make active and Delete are disabled on the active script', () => {
      mockedUseSieveScripts.mockReturnValue(scriptsResult({ scripts: [{ name: 'a', active: true }] }))

      render(<FiltersPanel accountId="test" />)

      expect(screen.getByRole('button', { name: 'Make active' })).toBeDisabled()
      expect(screen.getByRole('button', { name: 'Delete…' })).toBeDisabled()
    })
  })

  describe('the auto-reply badge', () => {
    const scripts = [
      { name: 'a', active: true },
      { name: 'b', active: false },
    ]
    const on = { available: true, dates: true, on: true, ended: false, scheduled: false, subject: 'Away', body: 'Back soon', days: 7 } as const

    it('marks only the active script while the auto-reply is on', async () => {
      mockedUseSieveScripts.mockReturnValue(scriptsResult({ scripts }))
      vi.mocked(getAutoReply).mockResolvedValue(on)

      render(<FiltersPanel accountId="test" />)

      const badge = await screen.findByText('auto-reply')
      expect(badge.closest('li')).toHaveTextContent(/^aauto-replyactive/)
      expect(screen.getAllByText('auto-reply')).toHaveLength(1)
    })

    it.each([
      ['off', { ...on, on: false }],
      ['ended', { ...on, ended: true, end: '2026-10-13' }],
      ['unavailable', { available: false as const }],
    ])('is not shown when %s', async (_name, value) => {
      mockedUseSieveScripts.mockReturnValue(scriptsResult({ scripts }))
      vi.mocked(getAutoReply).mockResolvedValue(value)

      render(<FiltersPanel accountId="test" />)

      await waitFor(() => expect(getAutoReply).toHaveBeenCalled())
      await act(async () => {})
      expect(screen.queryByText('auto-reply')).not.toBeInTheDocument()
    })
  })

  it('says the server has no filters when none is set up', () => {
    mockedUseFilters.mockReturnValue(filtersResult(null, { status: 'not-configured' }))

    render(<FiltersPanel accountId="test" />)

    expect(screen.getByText("This server doesn't offer filters.")).toBeInTheDocument()
  })

  it('says the server has no filters when it lacks them', () => {
    mockedUseFilters.mockReturnValue(filtersResult(null, { status: 'unsupported' }))

    render(<FiltersPanel accountId="test" />)

    expect(screen.getByText("This server doesn't offer filters.")).toBeInTheDocument()
  })

  it('renders a distinct error state with the error message', () => {
    mockedUseFilters.mockReturnValue(
      filtersResult(null, {
        status: 'error',
        error: new ApiError({ status: 502, code: 'imap_unavailable', message: 'server down' }),
      }),
    )

    render(<FiltersPanel accountId="test" />)

    expect(screen.getByRole('alert')).toHaveTextContent('server down')
  })
})
