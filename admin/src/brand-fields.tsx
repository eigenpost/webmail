/**
 * The brand's fields, as the Brand page and setup show them: styled file pickers that check a file
 * before it is taken (the logos, the icons), colours as a swatch and their hex value, folded parts of
 * the page, and the previews.
 */
import { useRef, type CSSProperties, type ReactNode } from 'react'
import { ChevronRightIcon, UploadIcon, XIcon } from 'lucide-react'
import { Button } from '@imapio/ui/components/button'
import { Card, CardContent, CardHeader, CardTitle } from '@imapio/ui/components/card'
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from '@imapio/ui/components/collapsible'
import { Input } from '@imapio/ui/components/input'
import { Label } from '@imapio/ui/components/label'
import { cn } from '@imapio/ui/lib/utils'
import { useT, type Translate } from '@/i18n'
import { HEX, paletteFor, textOn, type BrandMode, type Palette } from '@/brand-colors'

const DEFAULT_ACCENT = '#171717'

/** The width and height of a picked image, or null when it can't be read as one. */
async function imageSize(file: File): Promise<{ width: number; height: number } | null> {
  const url = URL.createObjectURL(file)
  try {
    return await new Promise((resolve) => {
      const image = new Image()
      image.onload = () => resolve({ width: image.naturalWidth, height: image.naturalHeight })
      image.onerror = () => resolve(null)
      image.src = url
    })
  } finally {
    URL.revokeObjectURL(url)
  }
}

/** What each kind of file takes, as the server checks it; the reason in words when a file doesn't fit. */
export type BrandFileKind = 'logo' | 'icon' | 'favicon'

const KB = 1024

async function fileProblem(kind: BrandFileKind, file: File, t: Translate): Promise<string | null> {
  const svg = file.type === 'image/svg+xml'
  const png = file.type === 'image/png'
  if (kind === 'logo') {
    if (!svg && !png) return t('admin.brand.logoType')
    if (file.size > 256 * KB) return t('admin.brand.logoSize')
    return null
  }
  if (kind === 'icon') {
    if (!png) return t('admin.brand.iconRule')
    if (file.size > 512 * KB) return t('admin.brand.iconRule')
    const size = await imageSize(file)
    if (size === null || size.width !== size.height || size.width < 512) return t('admin.brand.iconRule')
    return null
  }
  if (!svg && !png) return t('admin.brand.faviconRule')
  if (file.size > 100 * KB) return t('admin.brand.faviconRule')
  if (png) {
    const size = await imageSize(file)
    if (size === null || size.width !== size.height || size.width < 32) return t('admin.brand.faviconRule')
  }
  return null
}

const ACCEPT: Record<BrandFileKind, string> = {
  logo: '.svg,.png,image/svg+xml,image/png',
  icon: '.png,image/png',
  favicon: '.svg,.png,image/svg+xml,image/png',
}

/**
 * One file of the brand: its label, Choose file, Remove once there is a file, a line saying what is
 * there or what is taken, and a refusal in place. The browser's own file field stays for the label
 * but out of the tab order: Choose file is the one stop.
 */
export function BrandFileField({
  id,
  kind,
  label,
  removeLabel,
  hint,
  emptyHint,
  hasFile,
  fileName,
  error,
  onPick,
  onError,
  onRemove,
  children,
}: {
  id: string
  kind: BrandFileKind
  label: string
  removeLabel: string
  /** What is taken, under the buttons while a file is there. */
  hint: string
  /** The line while there is none. */
  emptyHint: string
  hasFile: boolean
  /** The file picked and not yet saved. */
  fileName: string | null
  error: string | null
  onPick: (file: File) => void
  onError: (text: string | null) => void
  onRemove: () => void
  /** Settings that apply once there is a file, under it. */
  children?: ReactNode
}) {
  const t = useT()
  const fileInput = useRef<HTMLInputElement>(null)
  const inputId = `${id}-${kind}`

  function clearFileInput() {
    if (fileInput.current !== null) fileInput.current.value = ''
  }

  async function pick(file: File | undefined) {
    onError(null)
    if (file === undefined) return
    const problem = await fileProblem(kind, file, t)
    if (problem !== null) {
      onError(problem)
      clearFileInput()
      return
    }
    onPick(file)
  }

  return (
    <div className="flex flex-col gap-1.5">
      <Label id={`${inputId}-label`} htmlFor={inputId}>
        {label}
      </Label>
      <input
        ref={fileInput}
        id={inputId}
        type="file"
        tabIndex={-1}
        accept={ACCEPT[kind]}
        className="sr-only"
        aria-invalid={error !== null}
        aria-describedby={error !== null ? `${inputId}-error` : `${inputId}-hint`}
        onChange={(event) => void pick(event.target.files?.[0])}
      />
      <div className="flex flex-wrap items-center gap-2">
        <Button
          id={`${inputId}-choose`}
          type="button"
          variant="outline"
          size="sm"
          aria-labelledby={`${inputId}-label ${inputId}-choose`}
          aria-describedby={error !== null ? `${inputId}-error` : `${inputId}-hint`}
          onClick={() => fileInput.current?.click()}
        >
          <UploadIcon data-icon="inline-start" />
          {t('admin.brand.chooseLogo')}
        </Button>
        {hasFile && (
          <Button
            type="button"
            variant="ghost"
            size="sm"
            onClick={() => {
              clearFileInput()
              onRemove()
            }}
          >
            {removeLabel}
          </Button>
        )}
      </div>
      <p id={`${inputId}-hint`} className="text-xs text-muted-foreground">
        {fileName ?? (hasFile ? hint : emptyHint)}
      </p>
      {error !== null && (
        <p id={`${inputId}-error`} role="alert" className="text-sm text-destructive">
          {error}
        </p>
      )}
      {children}
    </div>
  )
}

/** The logo's file field, as setup shows it. */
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
  fileName: string | null
  error: string | null
  onPick: (file: File) => void
  onError: (text: string | null) => void
  onRemove: () => void
}) {
  const t = useT()
  return (
    <BrandFileField
      id={id}
      kind="logo"
      label={t('admin.brand.logo')}
      removeLabel={t('admin.brand.removeLogo')}
      hint={t('admin.brand.logoHint')}
      emptyHint={t('admin.brand.noLogoHint')}
      hasFile={hasLogo}
      fileName={fileName}
      error={error}
      onPick={onPick}
      onError={onError}
      onRemove={onRemove}
    />
  )
}

/**
 * One colour: a swatch, its hex value, and a small × to unset it once set. Unset, the swatch shows the
 * colour that applies instead with a dashed edge, and the hex field shows it as its placeholder (or a
 * word, such as "Same as light"). The swatch opens the system picker for a pointer; the keyboard types
 * the hex, so the swatch takes no tab stop.
 */
export function ColourField({
  id,
  label,
  pickerLabel,
  resetLabel,
  value,
  fallback,
  placeholder,
  error,
  note,
  onChange,
}: {
  id: string
  label: string
  /** The swatch's name: "Pick Page colour, dark". */
  pickerLabel: string
  /** The ×'s name: "Reset Page colour". */
  resetLabel: string
  value: string
  /** The colour that applies while unset. */
  fallback: string
  /** The hex field's placeholder; the fallback's hex when not given. */
  placeholder?: string
  error?: string | null
  /** A short word beside the field, such as "Too faint"; not a refusal. */
  note?: string | null
  onChange: (value: string) => void
}) {
  const typed = value.trim()
  const valid = HEX.test(typed)
  const empty = typed === ''
  const errorId = `${id}-error`
  const noteId = `${id}-note`
  const describedBy = [error ? errorId : null, note ? noteId : null].filter((item) => item !== null).join(' ') || undefined
  return (
    <div className="flex min-w-0 flex-col gap-1.5">
      <Label htmlFor={id}>{label}</Label>
      <div className="flex items-center gap-2">
        <span className="relative flex shrink-0">
          <input
            type="color"
            tabIndex={-1}
            aria-label={pickerLabel}
            value={valid ? typed.toLowerCase() : fallback}
            onChange={(event) => onChange(event.target.value)}
            className="peer absolute inset-0 size-full cursor-pointer opacity-0"
          />
          <span
            aria-hidden="true"
            className={cn('size-8 rounded-lg border-2 pointer-coarse:size-11', empty || !valid ? 'border-dashed border-muted-foreground/60' : 'border-input')}
            style={{ background: valid ? typed : fallback }}
          />
        </span>
        <div className="relative min-w-0 flex-1">
          <Input
            id={id}
            autoComplete="off"
            spellCheck={false}
            dir="ltr"
            placeholder={placeholder ?? fallback}
            className={cn('font-mono placeholder:font-sans', !empty && 'pe-8')}
            value={value}
            aria-invalid={Boolean(error) || (!empty && !valid) || undefined}
            aria-describedby={describedBy}
            onChange={(event) => onChange(event.target.value)}
          />
          {!empty && (
            <Button
              type="button"
              variant="ghost"
              size="icon-xs"
              aria-label={resetLabel}
              className="absolute end-1 top-1/2 -translate-y-1/2 text-muted-foreground hover:text-foreground"
              onClick={() => onChange('')}
            >
              <XIcon />
            </Button>
          )}
        </div>
        {note && (
          <span id={noteId} className="shrink-0 text-sm text-destructive">
            {note}
          </span>
        )}
      </div>
      {error && (
        <p id={errorId} role="alert" className="text-sm text-destructive">
          {error}
        </p>
      )}
    </div>
  )
}

/** A card of the page: its title, and its fields under it. */
export function BrandCard({ id, title, children }: { id: string; title: string; children: ReactNode }) {
  return (
    <section aria-labelledby={`${id}-title`}>
      <Card>
        <CardHeader>
          <CardTitle className="text-lg font-semibold tracking-tight">
            <h2 id={`${id}-title`}>{title}</h2>
          </CardTitle>
        </CardHeader>
        <CardContent className="flex flex-col gap-5">{children}</CardContent>
      </Card>
    </section>
  )
}

/** A card folded to its title until opened; the title is the one button that opens it. */
export function FoldCard({
  id,
  title,
  open,
  onOpenChange,
  children,
}: {
  id: string
  title: string
  open: boolean
  onOpenChange: (open: boolean) => void
  children: ReactNode
}) {
  return (
    <section aria-labelledby={`${id}-title`}>
      <Card className="gap-0 py-0">
        <Collapsible open={open} onOpenChange={onOpenChange}>
          <h2 id={`${id}-title`} className="text-lg font-semibold tracking-tight">
            <CollapsibleTrigger className="flex w-full items-center gap-2 rounded-xl px-4 py-3.5 text-start outline-none hover:bg-muted/50 focus-visible:ring-2 focus-visible:ring-ring pointer-coarse:min-h-11 [&[data-panel-open]>svg]:rotate-90 rtl:[&[data-panel-open]>svg]:-rotate-90">
              <ChevronRightIcon aria-hidden="true" className="size-4 shrink-0 text-muted-foreground transition-transform duration-(--motion-fast) ease-motion rtl:-scale-x-100" />
              {title}
            </CollapsibleTrigger>
          </h2>
          <CollapsibleContent>
            <div className="flex flex-col gap-5 px-4 pt-1 pb-4">{children}</div>
          </CollapsibleContent>
        </Collapsible>
      </Card>
    </section>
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

/**
 * One mode of the brand in miniature: a browser tab with its icon, the webmail's sidebar with the logo
 * at its height, and the top bar with the compact mark (the icon, else the logo, else the first
 * letter) and an accent button, in that mode's colours. A drawing only: what it shows in words is
 * said beside it.
 */
export function ModePreview({
  mode,
  name,
  logoUrl,
  iconUrl,
  tabIconUrl,
  logoHeight,
  accent,
  surfaces,
}: {
  mode: BrandMode
  name: string
  logoUrl: string | null
  iconUrl: string | null
  tabIconUrl: string
  logoHeight: number
  /** The accent this mode uses, when it reads there; `null` for the default. */
  accent: string | null
  surfaces: Partial<Palette>
}) {
  const palette = paletteFor(mode, surfaces)
  const primary = accent ?? palette.highlight
  const mark = iconUrl ?? logoUrl
  const letter = (
    <span className="flex size-5 shrink-0 items-center justify-center rounded text-[0.625rem] font-semibold" style={{ background: primary, color: textOn(primary) }}>
      {name.charAt(0).toUpperCase()}
    </span>
  )
  return (
    <div aria-hidden="true" inert className="overflow-hidden rounded-lg border text-[0.6875rem]" style={{ background: palette.background, color: palette.foreground, borderColor: palette.border }}>
      <div className="flex items-center gap-1.5 px-2 py-1.5" style={{ background: palette.muted }}>
        <span className="flex min-w-0 max-w-40 items-center gap-1.5 rounded-t-md px-2 py-1" style={{ background: palette.background }}>
          <img src={tabIconUrl} alt="" className="size-3.5 shrink-0 object-contain" />
          <span className="truncate">{name}</span>
        </span>
      </div>
      <div className="flex min-h-44">
        <div className="flex w-36 shrink-0 flex-col gap-2 border-e p-2" style={{ background: palette.sidebar, color: palette.sidebarForeground, borderColor: palette.border }}>
          <div className="flex min-h-6 items-center overflow-hidden">
            {logoUrl !== null ? (
              <img src={logoUrl} alt="" className="w-auto max-w-full object-contain object-left" style={{ height: logoHeight }} />
            ) : (
              <span className="flex min-w-0 items-center gap-1.5">
                {letter}
                <span className="truncate font-semibold">{name}</span>
              </span>
            )}
          </div>
          <span className="h-5 rounded" style={{ background: palette.muted }} />
          <span className="h-2 w-3/4 rounded" style={{ background: palette.border }} />
          <span className="h-2 w-2/3 rounded" style={{ background: palette.border }} />
        </div>
        <div className="flex min-w-0 flex-1 flex-col">
          <div className="flex items-center gap-2 border-b px-2 py-1.5" style={{ borderColor: palette.border }}>
            {mark !== null ? <img src={mark} alt="" className="size-5 rounded object-contain" /> : letter}
            <span className="h-2 flex-1 rounded" style={{ background: palette.muted }} />
            <span className="h-5 w-10 rounded" style={{ background: primary }} />
          </div>
          <div className="flex flex-1 flex-col gap-1.5 p-2">
            <div className="flex flex-col gap-1 rounded-md border p-2" style={{ background: palette.card, borderColor: palette.border }}>
              <span className="h-2 w-1/2 rounded" style={{ background: palette.foreground }} />
              <span className="h-2 w-3/4 rounded" style={{ background: palette.mutedForeground }} />
            </div>
          </div>
        </div>
      </div>
    </div>
  )
}
