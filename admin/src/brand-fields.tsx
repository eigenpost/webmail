/**
 * The brand's logo and accent fields, as the Brand page and setup both show them: a styled file
 * picker that checks the file before it is taken, and the accent as a swatch and its hex value.
 */
import { useRef, type CSSProperties } from 'react'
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
          aria-describedby={hasLogo ? undefined : `${id}-logo-hint`}
          onClick={() => {
            clearFileInput()
            onRemove()
          }}
        >
          {t('admin.brand.removeLogo')}
        </Button>
      </div>
      {/* One line under the buttons: the file picked, or what's there and what's taken. */}
      <p id={`${id}-logo-hint`} className="text-xs text-muted-foreground">
        {fileName ?? (hasLogo ? t('admin.brand.logoHint') : t('admin.brand.noLogoHint'))}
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
            className={cn(
              'peer h-8 w-10 shrink-0 cursor-pointer rounded-lg border border-input bg-transparent p-0.5 outline-none focus-visible:border-ring focus-visible:ring-2 focus-visible:ring-ring pointer-coarse:h-11',
              empty && 'opacity-0',
            )}
          />
          {/* No accent yet: an empty swatch, so nothing reads as a colour already chosen; it carries the
              focus ring the see-through picker under it can't show. */}
          {empty && (
            <span
              aria-hidden="true"
              className="pointer-events-none absolute inset-0 rounded-lg border border-dashed border-input peer-focus-visible:border-ring peer-focus-visible:ring-2 peer-focus-visible:ring-ring"
            />
          )}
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

/**
 * The sign-in screen in miniature, as `AuthShell` draws it: the logo (or the name's mark and the
 * name) above a card whose button, focused field and link are in the accent. Not interactive.
 */
export function BrandPreview({ name, logoUrl, style }: { name: string; logoUrl: string | null; style: CSSProperties }) {
  const t = useT()
  return (
    <figure className="flex w-full max-w-xs flex-col gap-2">
      <figcaption className="text-xs font-medium text-muted-foreground">{t('admin.brand.preview')}</figcaption>
      <div aria-hidden="true" inert style={style} className="flex flex-col items-center gap-4 rounded-xl border bg-background p-5 text-foreground">
        {logoUrl !== null ? (
          <img src={logoUrl} alt="" className="h-6 w-auto max-w-40 object-contain" />
        ) : (
          <span className="flex min-w-0 items-center gap-2 text-sm">
            <span className="flex size-6 shrink-0 items-center justify-center rounded-md bg-primary text-sm font-semibold text-primary-foreground">
              {name.charAt(0).toUpperCase()}
            </span>
            <span className="truncate font-semibold">{name}</span>
          </span>
        )}
        <div className="flex w-full flex-col gap-3 rounded-xl bg-card p-4 ring-1 ring-foreground/10">
          <span className="text-sm font-medium">{t('auth.actions.signIn')}</span>
          {/* The field as it looks with focus: the ring is the accent. */}
          <span className="h-8 rounded-lg border border-ring ring-2 ring-ring/40" />
          <span className="h-8 rounded-lg border border-input" />
          <span className="flex h-8 items-center justify-center rounded-lg bg-primary text-sm font-medium text-primary-foreground">
            {t('auth.actions.signIn')}
          </span>
        </div>
      </div>
    </figure>
  )
}
