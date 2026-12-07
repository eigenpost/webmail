/** The signature limit, in a file of its own so each signature can be a light stand-in: twenty
 * real editors take seconds to mount, and the limit is the section's rule, not the editor's. */
import { render, screen } from '@testing-library/react'
import { MemoryRouter } from 'react-router'
import { describe, expect, it, vi } from 'vitest'
import { NotifyProvider } from '@eigenpost/ui/components/notice-host'
import { SignaturesSettingsSection } from '@/components/signatures-settings-section'
import type { SignatureEditorProps } from '@/components/signature-editor'
import type { Signature } from '@eigenpost/api/types'

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return { ...actual, listSignatures: vi.fn() }
})

vi.mock('@/components/signature-editor', () => ({
  SignatureEditor: ({ signature }: SignatureEditorProps) => <p>{signature?.name ?? 'New'}</p>,
}))

import { listSignatures } from '@/lib/api'

const FULL: Signature = { id: 's-full', name: 'Full', html: '<p>Alice Example</p>', updatedAt: '2026-10-27T10:00:00Z' }

describe('SignaturesSettingsSection', () => {
  it('offers no New signature at 20', async () => {
    vi.mocked(listSignatures).mockResolvedValue(
      Array.from({ length: 20 }, (_, i) => ({ ...FULL, id: `s-${i}`, name: `Sig ${i}` })),
    )
    render(
      <MemoryRouter>
        <NotifyProvider>
          <SignaturesSettingsSection />
        </NotifyProvider>
      </MemoryRouter>,
    )

    expect(await screen.findByText('Sig 19')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'New signature' })).not.toBeInTheDocument()
  })
})
