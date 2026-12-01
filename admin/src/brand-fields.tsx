/**
 * The brand's logo and accent fields, as the Brand page and setup both show them: a styled file
 * picker that checks the file before it is taken, and the accent as a swatch and its hex value.
 */
import { useRef } from 'react'
import { UploadIcon } from 'lucide-react'
import { Button } from '@imapio/ui/components/button'
import { Input } from '@imapio/ui/components/input'
import { Label } from '@imapio/ui/components/label'
import { cn } from '@imapio/ui/lib/utils'
import { useT } from '@/i18n'
import { HEX } from '@/brand-colors'

const LOGO_MAX_BYTES = 256 * 1024
const LOGO_TYPES = ['image/svg+xml', 'image/png']
const DEFAULT_ACCENT = '#171717'

export function LogoField({
  id,
  hasLogo,
  fileName,
  error,
  onPick,
  onError,
  onRemove,
}: {
  id: string
  hasLogo: boolean
  /** The file picked and not yet saved. */
  fileName: string | null
  error: string | null
  onPick: (file: File) => void
  onError: (text: string | null) => void
  onRemove: () => void
}) {
  const t = useT()
  const fileInput = useRef<HTMLInputElement>(null)

  function clearFileInput() {
    if (fileInput.current !== null) fileInput.current.value = ''
  }

  function pick(file: File | undefined) {
    onError(null)
    if (file === undefined) return
    if (!LOGO_TYPES.includes(file.type)) {
      onError(t('admin.brand.logoType'))
      clearFileInput()
      return
    }
    if (file.size > LOGO_MAX_BYTES) {
      onError(t('admin.brand.logoSize'))
      clearFileInput()
      return
    }
    onPick(file)
  }

  return (
    <div className="flex flex-col gap-1.5">
      <Label htmlFor={`${id}-logo`}>{t('admin.brand.logo')}</Label>
      {/* The browser's own file field can't be styled; it stays for the label and keyboard, out of sight. */}
      <input
        ref={fileInput}
        id={`${id}-logo`}
        type="file"
        accept=".svg,.png,image/svg+xml,image/png"
        className="sr-only"
        aria-invalid={error !== null}
        aria-describedby={error !== null ? `${id}-logo-error` : `${id}-logo-hint`}
        onChange={(event) => pick(event.target.files?.[0])}
      />
      <div className="flex flex-wrap items-center gap-2">
        <Button type="button" variant="outline" size="sm" onClick={() => fileInput.current?.click()}>
          <UploadIcon data-icon="inline-start" />
          {t('admin.brand.chooseLogo')}
        </Button>
        <Button
          type="button"
          variant="ghost"
          size="sm"
          disabled={!hasLogo}
          aria-describedby={hasLogo ? undefined : `${id}-no-logo`}
          onClick={() => {
            clearFileInput()
            onRemove()
          }}
        >
          {t('admin.brand.removeLogo')}
        </Button>
        {!hasLogo && (
          <span id={`${id}-no-logo`} className="text-xs text-muted-foreground">
            {t('admin.brand.noLogo')}
          </span>
        )}
      </div>
      <p id={`${id}-logo-hint`} className="text-xs text-muted-foreground">
        {fileName ?? t('admin.brand.logoHint')}
      </p>
      {error !== null && (
        <p id={`${id}-logo-error`} role="alert" className="text-sm text-destructive">
          {error}
        </p>
      )}
    </div>
  )
}

export function AccentField({
  id,
  value,
  onChange,
  error,
  required = true,
}: {
  id: string
  value: string
  onChange: (value: string) => void
  error: string | null
  required?: boolean
}) {
  const t = useT()
  const valid = HEX.test(value.trim())
  const empty = value.trim() === ''
  return (
    <div className="flex flex-col gap-1.5">
      <Label htmlFor={`${id}-accent`}>{t('admin.brand.accent')}</Label>
      <div className="flex items-center gap-2">
        <span className="relative flex">
          <input
            type="color"
            aria-label={t('admin.brand.accentPicker')}
            value={valid ? value.trim().toLowerCase() : DEFAULT_ACCENT}
            onChange={(event) => onChange(event.target.value)}
            className={cn('h-8 w-10 shrink-0 cursor-pointer rounded-lg border border-input bg-transparent p-0.5', empty && 'opacity-0')}
          />
          {/* No accent yet: an empty swatch, so nothing reads as a colour already chosen. */}
          {empty && <span aria-hidden="true" className="pointer-events-none absolute inset-0 rounded-lg border border-dashed border-input" />}
        </span>
        <Input
          id={`${id}-accent`}
          required={required}
          autoComplete="off"
          spellCheck={false}
          dir="ltr"
          placeholder="#rrggbb"
          className="min-w-0 flex-1 font-mono placeholder:font-sans placeholder:italic"
          value={value}
          aria-invalid={error !== null}
          aria-describedby={error !== null ? `${id}-accent-error` : undefined}
          onChange={(event) => onChange(event.target.value)}
        />
      </div>
      {error !== null && (
        <p id={`${id}-accent-error`} role="alert" className="text-sm text-destructive">
          {error}
        </p>
      )}
    </div>
  )
}
