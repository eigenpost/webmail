import { render, screen, fireEvent, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { FilterEditor } from '@/components/filter-editor'
import { ApiError } from '@/lib/api'

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return {
    ...actual,
    getScript: vi.fn(),
  }
})

import { getScript } from '@/lib/api'

describe('FilterEditor', () => {
  beforeEach(() => {
    vi.mocked(getScript).mockReset()
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('fetches and displays the existing script content for a non-new script', async () => {
    vi.mocked(getScript).mockResolvedValueOnce({ name: 'a', content: 'require ["fileinto"];', active: false })

    render(
      <FilterEditor
        accountId="test"
        name="a"
        isNew={false}
        active={false}
        onSave={vi.fn()}
        onActivate={vi.fn()}
        onDelete={vi.fn()}
      />,
    )

    await waitFor(() => expect(screen.getByRole('textbox')).toHaveValue('require ["fileinto"];'))
    expect(getScript).toHaveBeenCalledWith('test', 'a')
  })

  it('starts with empty content for a new script without fetching', () => {
    render(
      <FilterEditor
        accountId="test"
        name="brand-new"
        isNew
        active={false}
        onSave={vi.fn()}
        onActivate={vi.fn()}
        onDelete={vi.fn()}
      />,
    )

    expect(screen.getByRole('textbox')).toHaveValue('')
    expect(getScript).not.toHaveBeenCalled()
  })

  it('calls onSave with the current name and edited content', async () => {
    const onSave = vi.fn().mockResolvedValue(undefined)

    render(
      <FilterEditor
        accountId="test"
        name="brand-new"
        isNew
        active={false}
        onSave={onSave}
        onActivate={vi.fn()}
        onDelete={vi.fn()}
      />,
    )

    fireEvent.change(screen.getByRole('textbox'), { target: { value: 'require ["fileinto"];' } })
    fireEvent.click(screen.getByRole('button', { name: /save/i }))

    await waitFor(() => expect(onSave).toHaveBeenCalledWith('brand-new', 'require ["fileinto"];'))
  })

  it('renders the server script_rejected message verbatim on a failed save', async () => {
    const rejection = new ApiError({ status: 422, code: 'script_rejected', message: 'line 3: missing require' })
    const onSave = vi.fn().mockRejectedValue(rejection)

    render(
      <FilterEditor
        accountId="test"
        name="brand-new"
        isNew
        active={false}
        onSave={onSave}
        onActivate={vi.fn()}
        onDelete={vi.fn()}
      />,
    )

    fireEvent.click(screen.getByRole('button', { name: /save/i }))

    expect(await screen.findByRole('alert')).toHaveTextContent('line 3: missing require')
  })

  it('disables Save while a save is in flight', async () => {
    let resolveSave!: () => void
    const onSave = vi.fn(
      () =>
        new Promise<void>((resolve) => {
          resolveSave = resolve
        }),
    )

    render(
      <FilterEditor
        accountId="test"
        name="brand-new"
        isNew
        active={false}
        onSave={onSave}
        onActivate={vi.fn()}
        onDelete={vi.fn()}
      />,
    )

    fireEvent.click(screen.getByRole('button', { name: /save/i }))

    expect(screen.getByRole('button', { name: /saving/i })).toBeDisabled()

    resolveSave()
    await waitFor(() => expect(screen.getByRole('button', { name: /^save$/i })).not.toBeDisabled())
  })

  it('calls onActivate and onDelete with the script name', async () => {
    vi.mocked(getScript).mockResolvedValueOnce({ name: 'a', content: 'x', active: false })
    const onActivate = vi.fn().mockResolvedValue(undefined)
    const onDelete = vi.fn().mockResolvedValue(undefined)

    render(
      <FilterEditor
        accountId="test"
        name="a"
        isNew={false}
        active={false}
        onSave={vi.fn()}
        onActivate={onActivate}
        onDelete={onDelete}
      />,
    )

    await waitFor(() => expect(screen.getByRole('textbox')).toHaveValue('x'))

    fireEvent.click(screen.getByRole('button', { name: /activate/i }))
    await waitFor(() => expect(onActivate).toHaveBeenCalledWith('a'))

    fireEvent.click(screen.getByRole('button', { name: /delete/i }))
    fireEvent.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Delete' }))
    await waitFor(() => expect(onDelete).toHaveBeenCalledWith('a'))
  })

  it('Delete asks first (specs/023): "Delete <name>?", and Cancel deletes nothing', async () => {
    vi.mocked(getScript).mockResolvedValueOnce({ name: 'vacation', content: 'x', active: false })
    const onDelete = vi.fn().mockResolvedValue(undefined)

    render(
      <FilterEditor
        accountId="test"
        name="vacation"
        isNew={false}
        active={false}
        onSave={vi.fn()}
        onActivate={vi.fn()}
        onDelete={onDelete}
      />,
    )
    await waitFor(() => expect(screen.getByRole('textbox')).toHaveValue('x'))

    fireEvent.click(screen.getByRole('button', { name: /delete/i }))

    const dialog = await screen.findByRole('alertdialog', { name: 'Delete vacation?' })
    expect(within(dialog).getByRole('button', { name: 'Delete' })).toBeInTheDocument()
    expect(onDelete).not.toHaveBeenCalled()

    fireEvent.click(within(dialog).getByRole('button', { name: 'Cancel' }))

    await waitFor(() => expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument())
    expect(onDelete).not.toHaveBeenCalled()
  })

  it('disables Activate and Delete for a new (unsaved) script', () => {
    render(
      <FilterEditor
        accountId="test"
        name="brand-new"
        isNew
        active={false}
        onSave={vi.fn()}
        onActivate={vi.fn()}
        onDelete={vi.fn()}
      />,
    )

    expect(screen.getByRole('button', { name: /activate/i })).toHaveAttribute('aria-disabled', 'true')
    expect(screen.getByRole('button', { name: /delete/i })).toBeDisabled()
  })

  it('Activate and Delete are disabled on the active script', async () => {
    vi.mocked(getScript).mockResolvedValueOnce({ name: 'a', content: 'x', active: true })
    const onActivate = vi.fn()

    render(
      <FilterEditor accountId="test" name="a" isNew={false} active onSave={vi.fn()} onActivate={onActivate} onDelete={vi.fn()} />,
    )
    await waitFor(() => expect(screen.getByRole('textbox')).toHaveValue('x'))

    const activate = screen.getByRole('button', { name: /activate/i })
    expect(activate).toHaveAttribute('aria-disabled', 'true')
    fireEvent.click(activate)
    expect(onActivate).not.toHaveBeenCalled()
    expect(screen.getByRole('button', { name: /delete/i })).toBeDisabled()
  })
})
