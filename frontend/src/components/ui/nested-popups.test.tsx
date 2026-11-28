import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { useState } from 'react'
import { describe, expect, it } from 'vitest'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogTitle } from '@/components/ui/dialog'
import { Sheet, SheetContent, SheetTitle } from '@/components/ui/sheet'

/** A press on a backdrop, as a finger or a mouse sends it. */
function press(element: Element) {
  fireEvent.pointerDown(element)
  fireEvent.mouseDown(element)
  fireEvent.pointerUp(element)
  fireEvent.mouseUp(element)
  fireEvent.click(element)
}

/** The sidebar sheet, and a second popup opened from inside it (a folder's actions). */
function Nested({ inner }: { inner: 'sheet' | 'dialog' }) {
  const [innerOpen, setInnerOpen] = useState(false)
  return (
    <Sheet open>
      <SheetContent side="start">
        <SheetTitle>Folders</SheetTitle>
        <Button type="button" onClick={() => setInnerOpen(true)}>
          Receipts actions
        </Button>
        {inner === 'sheet' ? (
          <Sheet open={innerOpen} onOpenChange={setInnerOpen}>
            <SheetContent side="bottom">
              <SheetTitle>Receipts</SheetTitle>
            </SheetContent>
          </Sheet>
        ) : (
          <Dialog open={innerOpen} onOpenChange={setInnerOpen}>
            <DialogContent>
              <DialogTitle>Receipts</DialogTitle>
            </DialogContent>
          </Dialog>
        )}
      </SheetContent>
    </Sheet>
  )
}

describe.each(['sheet', 'dialog'] as const)('a %s opened inside a sheet', (inner) => {
  it('has its own backdrop, and a press on it closes only the inner one', async () => {
    render(<Nested inner={inner} />)
    expect(document.querySelectorAll('[data-slot="sheet-overlay"], [data-slot="dialog-overlay"]')).toHaveLength(1)

    fireEvent.click(screen.getByRole('button', { name: 'Receipts actions' }))
    await screen.findByRole('dialog', { name: 'Receipts' })
    const backdrops = document.querySelectorAll('[data-slot="sheet-overlay"], [data-slot="dialog-overlay"]')
    expect(backdrops).toHaveLength(2)

    press(backdrops[1])
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Receipts' })).not.toBeInTheDocument())
    expect(screen.getByRole('dialog', { name: 'Folders' })).toBeInTheDocument()
  })
})
