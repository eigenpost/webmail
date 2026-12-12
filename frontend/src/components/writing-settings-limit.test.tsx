/** The signature limit, in a file of its own so each signature can be a light stand-in: twenty
 * real editors take seconds to mount, and the limit is the page's rule, not the editor's. */
import { screen } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { WritingSettingsSection } from '@/components/writing-settings-section'
import type { SignatureEditorProps } from '@/components/signature-editor'
import type { Signature } from '@eigenpost/api/types'
import { useAccounts } from '@/hooks/use-accounts'
import { renderWithPreferences } from '@/test-utils/settings'

vi.mock('@/hooks/use-accounts', () => ({ useAccounts: vi.fn() }))
vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return { ...actual, listSignatures: vi.fn() }
})

vi.mock('@/components/signature-editor', () => ({
  SignatureEditor: ({ signature }: SignatureEditorProps) => <p>{signature?.name ?? 'New'}</p>,
}))

import { listSignatures } from '@/lib/api'

const FULL: Signature = { id: 's-full', name: 'Full', html: '<p>Alice Example</p>', updatedAt: '2026-10-27T10:00:00Z' }

describe('WritingSettingsSection', () => {
  it('keeps New signature, disabled, at 20', async () => {
    vi.mocked(useAccounts).mockReturnValue({ data: [], error: null, loading: false, refetch: vi.fn() })
    vi.mocked(listSignatures).mockResolvedValue(Array.from({ length: 20 }, (_, i) => ({ ...FULL, id: `s-${i}`, name: `Sig ${i}` })))
    renderWithPreferences(<WritingSettingsSection />)

    expect(await screen.findByText('Sig 19')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'New signature' })).toBeDisabled()
  })
})
