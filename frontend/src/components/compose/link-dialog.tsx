import { useId, useState } from 'react'
import { Button } from '@eigenpost/ui/components/button'
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@eigenpost/ui/components/dialog'
import { Input } from '@eigenpost/ui/components/input'
import { Label } from '@eigenpost/ui/components/label'
import { normalizeLink } from '@/lib/compose-link'
import { useT } from '@/i18n'

export interface LinkDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  /** The link under the cursor, if any. */
  initialHref: string
  /** Whether text is selected: the Text field shows only when it isn't. */
  hasSelection: boolean
  onApply: (href: string, text: string) => void
  onRemove: () => void
  /** Where focus goes once the dialog has closed (the editor), so Esc never leaves it on
   * the page, where the next Esc would close the message behind. */
  returnFocus: () => HTMLElement | null
}

/** Adds, changes or removes a link. */
export function LinkDialog({ open, onOpenChange, initialHref, hasSelection, onApply, onRemove, returnFocus }: LinkDialogProps) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-sm" finalFocus={() => returnFocus()}>
        {open && (
          <LinkForm
            initialHref={initialHref}
            hasSelection={hasSelection}
            onApply={onApply}
            onRemove={onRemove}
          />
        )}
      </DialogContent>
    </Dialog>
  )
}

function LinkForm({ initialHref, hasSelection, onApply, onRemove }: Omit<LinkDialogProps, 'open' | 'onOpenChange' | 'returnFocus'>) {
  const t = useT()
  const id = useId()
  const [href, setHref] = useState(initialHref)
  const [text, setText] = useState('')
  const [invalid, setInvalid] = useState(false)

  function handleSubmit(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault()
    // The dialog's form sits inside compose's form in the tree; keep Send out of it.
    event.stopPropagation()
    const link = normalizeLink(href)
    if (link === null) {
      setInvalid(true)
      return
    }
    onApply(link, text.trim())
  }

  return (
    <form onSubmit={handleSubmit} className="flex flex-col gap-4">
      <DialogHeader>
        {/* The field below says Link; the title is for screen readers only. */}
        <DialogTitle className="sr-only">{t('compose.link.title')}</DialogTitle>
      </DialogHeader>
      <div className="flex flex-col gap-2">
        <Label htmlFor={`${id}-href`}>{t('compose.link.address')}</Label>
        <Input
          id={`${id}-href`}
          value={href}
          autoFocus
          aria-invalid={invalid || undefined}
          aria-describedby={invalid ? `${id}-error` : undefined}
          onChange={(event) => {
            setHref(event.target.value)
            setInvalid(false)
          }}
        />
        {invalid && (
          <p id={`${id}-error`} className="text-sm text-destructive">
            {t('compose.link.invalid')}
          </p>
        )}
      </div>
      {!hasSelection && (
        <div className="flex flex-col gap-2">
          <Label htmlFor={`${id}-text`}>{t('compose.link.text')}</Label>
          <Input id={`${id}-text`} value={text} onChange={(event) => setText(event.target.value)} />
        </div>
      )}
      <DialogFooter>
        {initialHref !== '' && (
          <Button type="button" variant="ghost" onClick={onRemove}>
            {t('compose.link.remove')}
          </Button>
        )}
        <Button type="submit">{t('compose.link.apply')}</Button>
      </DialogFooter>
    </form>
  )
}
