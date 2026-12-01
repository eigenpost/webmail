/** Brand: per domain, saved over the file's, the file's brand back on asking, the logo checked before it is taken. */
import { fireEvent, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { deleteBrand, getBrand, listDomains, putBrand } from '@imapio/api'
import type { AdminBrand } from '@imapio/api/types'
import { domain, renderPage } from '@/test-render'
import { BrandSection } from '@/sections/brand-section'

vi.mock('@imapio/api', () => import('@/test-api').then((m) => m.mockedApi()))

function brand(rest: Partial<AdminBrand> = {}): AdminBrand {
  return { name: 'Example', accent: '#0a66c2', radius: null, logoUrl: null, source: 'file', ...rest }
}

const setup = () => userEvent.setup({ pointerEventsCheck: 0 })

beforeEach(() => {
  vi.clearAllMocks()
  localStorage.clear()
  vi.mocked(listDomains).mockResolvedValue([domain('example.org')])
})

describe('Brand', () => {
  it('loads the chosen domain’s brand and says where it comes from', async () => {
    vi.mocked(getBrand).mockResolvedValue(brand())
    renderPage(<BrandSection />, '/brand?domain=example.org')
    expect(await screen.findByLabelText('Name')).toHaveValue('Example')
    expect(getBrand).toHaveBeenCalledWith('example.org')
    expect(screen.getByText('Set in the operator file')).toBeInTheDocument()
  })

  it('saves name and accent', async () => {
    const user = setup()
    vi.mocked(getBrand).mockResolvedValue(brand())
    vi.mocked(putBrand).mockResolvedValue(brand({ source: 'dashboard' }))
    renderPage(<BrandSection />, '/brand?domain=example.org')
    const name = await screen.findByLabelText('Name')
    await user.clear(name)
    await user.type(name, 'Acme')
    await user.clear(screen.getByLabelText('Accent colour'))
    await user.type(screen.getByLabelText('Accent colour'), '#112233')
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(putBrand).toHaveBeenCalledWith('example.org', { name: 'Acme', accent: '#112233', radius: undefined, removeLogo: false }, undefined))
  })

  it('refuses an accent that is not a colour, on its field', async () => {
    const user = setup()
    vi.mocked(getBrand).mockResolvedValue(brand())
    renderPage(<BrandSection />, '/brand?domain=example.org')
    const accent = await screen.findByLabelText('Accent colour')
    await user.clear(accent)
    await user.type(accent, 'blue')
    await user.click(screen.getByRole('button', { name: 'Save' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('Use a colour like #0a66c2.')
    expect(accent).toHaveAttribute('aria-invalid', 'true')
    expect(putBrand).not.toHaveBeenCalled()
  })

  it('refuses a logo that is not SVG or PNG before it is taken', async () => {
    vi.mocked(getBrand).mockResolvedValue(brand())
    renderPage(<BrandSection />, '/brand?domain=example.org')
    const input = await screen.findByLabelText('Logo')
    fireEvent.change(input, { target: { files: [new File(['x'], 'logo.gif', { type: 'image/gif' })] } })
    expect(await screen.findByRole('alert')).toHaveTextContent('Choose an SVG or PNG file.')
  })

  it('offers Remove logo disabled when there is none', async () => {
    vi.mocked(getBrand).mockResolvedValue(brand())
    renderPage(<BrandSection />, '/brand?domain=example.org')
    expect(await screen.findByRole('button', { name: 'Remove logo' })).toBeDisabled()
    expect(screen.getByText('No logo · SVG or PNG, up to 256 KB')).toBeInTheDocument()
  })

  it('goes back to the file’s brand only when one is set here, after asking', async () => {
    const user = setup()
    vi.mocked(getBrand).mockResolvedValue(brand({ source: 'dashboard' }))
    vi.mocked(deleteBrand).mockResolvedValue(undefined)
    renderPage(<BrandSection />, '/brand?domain=example.org')
    await user.click(await screen.findByRole('button', { name: "Use the file's brand" }))
    const dialog = await screen.findByRole('alertdialog', { name: "Use the operator file's brand?" })
    await user.click(within(dialog).getByRole('button', { name: "Use the file's brand" }))
    await waitFor(() => expect(deleteBrand).toHaveBeenCalledWith('example.org'))
  })

  it('disables Use the file’s brand with the reason when nothing is set here', async () => {
    vi.mocked(getBrand).mockResolvedValue(brand({ source: 'file' }))
    renderPage(<BrandSection />, '/brand?domain=example.org')
    const button = await screen.findByRole('button', { name: "Use the file's brand" })
    expect(button).toBeDisabled()
    expect(button).toHaveAccessibleDescription('Not set in the dashboard')
  })
})
