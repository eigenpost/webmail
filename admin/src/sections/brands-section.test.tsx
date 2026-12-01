/** A brand's page: its design saved, the file's brands read-only, the logo checked before it is taken. */
import { fireEvent, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { listBrands, listDomains, updateBrand } from '@imapio/api'
import type { AdminBrand } from '@imapio/api/types'
import { domain, renderPage } from '@/test-render'
import { BrandEditor } from '@/sections/brands-section'

vi.mock('@imapio/api', () => import('@/test-api').then((m) => m.mockedApi()))

function brand(rest: Partial<AdminBrand> = {}): AdminBrand {
  return { id: 'b1', name: 'Example', accent: '#0a66c2', radius: null, logoUrl: null, source: 'dashboard', hosts: [], domains: ['example.org'], users: [], ...rest }
}

const setup = () => userEvent.setup({ pointerEventsCheck: 0 })

beforeEach(() => {
  vi.clearAllMocks()
  localStorage.clear()
  vi.mocked(listDomains).mockResolvedValue([domain('example.org')])
})

describe('Brand', () => {
  it('shows a file brand read-only, saying where it comes from', async () => {
    vi.mocked(listBrands).mockResolvedValue([brand({ source: 'file' })])
    renderPage(<BrandEditor />, '/brands/b1', { route: '/brands/:id' })
    expect(await screen.findByText('Set in the operator file')).toBeInTheDocument()
    expect(screen.queryByLabelText('Name')).not.toBeInTheDocument()
  })

  it('saves name and accent', async () => {
    const user = setup()
    vi.mocked(listBrands).mockResolvedValue([brand()])
    vi.mocked(updateBrand).mockResolvedValue(brand())
    renderPage(<BrandEditor />, '/brands/b1', { route: '/brands/:id' })
    const name = await screen.findByLabelText('Name')
    await user.clear(name)
    await user.type(name, 'Acme')
    await user.clear(screen.getByLabelText('Accent colour'))
    await user.type(screen.getByLabelText('Accent colour'), '#112233')
    await user.click(screen.getAllByRole('button', { name: 'Save' })[0]!)
    await waitFor(() => expect(updateBrand).toHaveBeenCalledWith('b1', { name: 'Acme', accent: '#112233', radius: undefined, removeLogo: false }, undefined))
  })

  it('refuses an accent that is not a colour, on its field', async () => {
    const user = setup()
    vi.mocked(listBrands).mockResolvedValue([brand()])
    renderPage(<BrandEditor />, '/brands/b1', { route: '/brands/:id' })
    const accent = await screen.findByLabelText('Accent colour')
    await user.clear(accent)
    await user.type(accent, 'blue')
    await user.click(screen.getAllByRole('button', { name: 'Save' })[0]!)
    expect(await screen.findByRole('alert')).toHaveTextContent('Use a colour like #0a66c2.')
    expect(accent).toHaveAttribute('aria-invalid', 'true')
    expect(updateBrand).not.toHaveBeenCalled()
  })

  it('refuses a logo that is not SVG or PNG before it is taken', async () => {
    vi.mocked(listBrands).mockResolvedValue([brand()])
    renderPage(<BrandEditor />, '/brands/b1', { route: '/brands/:id' })
    const input = await screen.findByLabelText('Logo')
    fireEvent.change(input, { target: { files: [new File(['x'], 'logo.gif', { type: 'image/gif' })] } })
    expect(await screen.findByRole('alert')).toHaveTextContent('Choose an SVG or PNG file.')
  })

  it('offers Remove logo disabled when there is none', async () => {
    vi.mocked(listBrands).mockResolvedValue([brand()])
    renderPage(<BrandEditor />, '/brands/b1', { route: '/brands/:id' })
    expect(await screen.findByRole('button', { name: 'Remove logo' })).toBeDisabled()
    expect(screen.getByText('No logo · SVG or PNG, up to 256 KB')).toBeInTheDocument()
  })
})
