/** Add a device: the inbox name and scope an Apple device's profile is asked for with. */
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { ReactNode } from 'react'
import { AddDeviceDialog } from '@/components/add-device'
import { createAppleDeviceLink } from '@/lib/api'

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return { ...actual, createAppleDeviceLink: vi.fn() }
})

// Verified at once: what is asked for is what these tests look at.
vi.mock('@/components/verify-dialog', () => ({
  VerifySteps: ({ close, children }: { close: () => void; children: (step: unknown) => ReactNode }) =>
    children({ grant: 'grant-1', close, reverify: vi.fn() }),
}))

function open(scope: 'both' | 'calendar' = 'both') {
  render(
    <AddDeviceDialog open onOpenChange={vi.fn()} accountId="a1" address="invoice@example.com" scope={scope} taken={[]} />,
  )
}

function asked() {
  return vi.mocked(createAppleDeviceLink).mock.calls[0]?.[1]
}

async function submit() {
  fireEvent.click(screen.getByRole('button', { name: 'Continue' }))
  await waitFor(() => expect(createAppleDeviceLink).toHaveBeenCalledOnce())
}

beforeEach(() => {
  vi.mocked(createAppleDeviceLink).mockReset()
  vi.mocked(createAppleDeviceLink).mockReturnValue(new Promise(() => {}))
})

afterEach(() => {
  window.eigenpostBrand = null
})

describe('AddDeviceDialog', () => {
  it('suggests the brand and the mailbox as the inbox name', async () => {
    window.eigenpostBrand = { name: 'Acme Trucks' } as typeof window.eigenpostBrand
    open()
    expect(screen.getByLabelText('Inbox name')).toHaveValue('Acme Trucks Invoice')
    await submit()
    expect(asked()).toMatchObject({ scope: 'both', description: 'Acme Trucks Invoice' })
  })

  it('suggests the address where there is no brand', () => {
    open()
    expect(screen.getByLabelText('Inbox name')).toHaveValue('invoice@example.com')
  })

  it('sends the typed name, and mail alone when chosen', async () => {
    open()
    fireEvent.change(screen.getByLabelText('Inbox name'), { target: { value: '  Invoices ' } })
    fireEvent.click(screen.getByRole('radio', { name: 'Mail' }))
    await submit()
    expect(asked()).toMatchObject({ scope: 'mail', description: 'Invoices' })
  })

  it('leaves the name to the server when cleared', async () => {
    open()
    fireEvent.change(screen.getByLabelText('Inbox name'), { target: { value: '' } })
    await submit()
    expect(asked()?.description).toBe('')
  })

  it('asks nothing about scope from the calendar, nor an inbox name for Android', () => {
    open('calendar')
    expect(screen.queryByRole('radio', { name: 'Mail and calendar' })).not.toBeInTheDocument()
    fireEvent.click(screen.getByText('Android'))
    expect(screen.queryByLabelText('Inbox name')).not.toBeInTheDocument()
  })
})
