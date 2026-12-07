/** A brand's page: its design saved, the logo checked before it is taken. */
import { fireEvent, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { listBrands, listDomains, updateBrand } from '@eigenpost/api'
import type { AdminBrand } from '@eigenpost/api/types'
import { domain, renderPage } from '@/test-render'
import { BrandEditor } from '@/sections/brands-section'

vi.mock('@eigenpost/api', () => import('@/test-api').then((m) => m.mockedApi()))

function brand(rest: Partial<AdminBrand> = {}): AdminBrand {
  return { id: 'b1', name: 'Example', accent: '#0a66c2', accentDark: null, radius: null, logoUrl: null, logoDarkUrl: null, iconUrl: null, faviconUrl: null, language: null, hosts: [], domains: ['example.org'], users: [], ...rest }
}

const setup = () => userEvent.setup({ pointerEventsCheck: 0 })

beforeEach(() => {
  vi.clearAllMocks()
  localStorage.clear()
  vi.mocked(listDomains).mockResolvedValue([domain('example.org')])
})

describe('Brand', () => {
  it('saves name and accent', async () => {
    const user = setup()
    vi.mocked(listBrands).mockResolvedValue([brand()])
    vi.mocked(updateBrand).mockResolvedValue(brand())
    renderPage(<BrandEditor />, '/brands/b1', { route: '/brands/:id' })
    const name = await screen.findByLabelText('Name')
    // Cleared, then pasted in one go: each keystroke would redraw the whole preview.
    await user.clear(name)
    await user.paste('Acme')
    const accent = screen.getByLabelText('Accent colour')
    await user.clear(accent)
    await user.paste('#112233')
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(updateBrand).toHaveBeenCalledWith(
        'b1',
        {
          name: 'Acme',
          accent: '#112233',
          accentDark: '',
          radius: undefined,
          language: '',
          logoHeight: 24,
          surfaces: {},
          surfacesLight: {},
          removeLogo: false,
          removeLogoDark: false,
          removeIcon: false,
          removeFavicon: false,
        },
        { logo: undefined, logoDark: undefined, icon: undefined, favicon: undefined },
      ),
    )
  })

  it('refuses an accent that is not a colour, on its field', async () => {
    const user = setup()
    vi.mocked(listBrands).mockResolvedValue([brand()])
    renderPage(<BrandEditor />, '/brands/b1', { route: '/brands/:id' })
    const accent = await screen.findByLabelText('Accent colour')
    await user.clear(accent)
    await user.type(accent, 'blue')
    await user.click(screen.getByRole('button', { name: 'Save' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('Use a colour like #0a66c2.')
    expect(accent).toHaveAttribute('aria-invalid', 'true')
    expect(updateBrand).not.toHaveBeenCalled()
  })

  it('refuses a logo that is not SVG or PNG before it is taken', async () => {
    vi.mocked(listBrands).mockResolvedValue([brand()])
    renderPage(<BrandEditor />, '/brands/b1', { route: '/brands/:id' })
    const input = await screen.findByLabelText('Logo', { selector: 'input' })
    fireEvent.change(input, { target: { files: [new File(['x'], 'logo.gif', { type: 'image/gif' })] } })
    expect(await screen.findByRole('alert')).toHaveTextContent('Choose an SVG or PNG file.')
  })

  it('offers Remove logo only when there is one', async () => {
    vi.mocked(listBrands).mockResolvedValue([brand()])
    renderPage(<BrandEditor />, '/brands/b1', { route: '/brands/:id' })
    expect(await screen.findByLabelText('Logo', { selector: 'input' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Remove logo' })).not.toBeInTheDocument()
    expect(screen.getByText('No logo · SVG or PNG, up to 256 KB')).toBeInTheDocument()
  })
})
