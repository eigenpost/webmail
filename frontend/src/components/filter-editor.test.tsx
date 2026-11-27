import { render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { FilterScriptViewer } from '@/components/filter-editor'
import { ApiError } from '@/lib/api'

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return {
    ...actual,
    getScript: vi.fn(),
  }
})

import { getScript } from '@/lib/api'

describe('FilterScriptViewer', () => {
  beforeEach(() => {
    vi.mocked(getScript).mockReset()
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('fetches and shows the script, read-only, with no way to save it', async () => {
    vi.mocked(getScript).mockResolvedValueOnce({ name: 'a', content: 'require ["fileinto"];', active: false })

    render(<FilterScriptViewer accountId="test" name="a" />)

    const text = await screen.findByRole('textbox')
    expect(text).toHaveValue('require ["fileinto"];')
    expect(text).toHaveAttribute('readonly')
    expect(getScript).toHaveBeenCalledWith('test', 'a')
    expect(screen.queryByRole('button', { name: /save/i })).not.toBeInTheDocument()
  })

  it("shows the server's error when the script can't be read", async () => {
    vi.mocked(getScript).mockRejectedValueOnce(new ApiError({ status: 502, code: 'imap_unavailable', message: 'server down' }))

    render(<FilterScriptViewer accountId="test" name="a" />)

    expect(await screen.findByRole('alert')).toHaveTextContent('server down')
  })
})
