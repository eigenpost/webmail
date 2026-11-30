/**
 * The admin app's Brand page, for the domain chosen in the top bar: the name, logo and accent the
 * sign-in screen and webmail show on that domain, with a small sign-in card in that brand, its button
 * and focus ring in the accent. A brand set here wins over the operator file's; "Use the file's
 * brand" drops it.
 */
import { useCallback, useEffect, useId, useRef, useState, type CSSProperties, type FormEvent } from 'react'
import { UploadIcon } from 'lucide-react'
import { deleteBrand, getBrand, putBrand } from '@imapio/api'
import type { AdminBrand, AdminSettingSource } from '@imapio/api/types'
import { Button } from '@imapio/ui/components/button'
import { Input } from '@imapio/ui/components/input'
import { Label } from '@imapio/ui/components/label'
import { Notice } from '@imapio/ui/components/notice'
import { UnavailableIf } from '@imapio/ui/components/unavailable'
import { useNotify } from '@imapio/ui/lib/notify'
import { cn } from '@imapio/ui/lib/utils'
import { AdminListSkeleton, AdminLoadError, ConfirmDialog, EmptyLine, Page, PageHeader, StatusBadge } from '@/sections/admin-shared'
import { adminErrorText, isNoServer, useAdminLoad } from '@/use-admin'
import { useDomains, useScope } from '@/scope-state'
import { useOfflineReason } from '@/offline'
import { useT, type TranslationKey } from '@/i18n'

const LOGO_MAX_BYTES = 256 * 1024
const LOGO_TYPES = ['image/svg+xml', 'image/png']
const HEX = /^#[0-9a-f]{6}$/i
const DEFAULT_ACCENT = '#171717'

const SOURCE_TEXT: Record<AdminSettingSource, TranslationKey> = {
  dashboard: 'admin.source.dashboard',
  file: 'admin.source.file',
  none: 'admin.source.none',
}

/** Black or white text on `hex`, whichever reads better (WCAG relative luminance). */
function textOn(hex: string): string {
  const channel = (offset: number) => {
    const value = parseInt(hex.slice(offset, offset + 2), 16) / 255
    return value <= 0.03928 ? value / 12.92 : ((value + 0.055) / 1.055) ** 2.4
  }
  const luminance = 0.2126 * channel(1) + 0.7152 * channel(3) + 0.0722 * channel(5)
  return (luminance + 0.05) / 0.05 >= 1.05 / (luminance + 0.05) ? '#000000' : '#ffffff'
}

export function BrandSection() {
  const t = useT()
  const domains = useDomains()
  const { domain } = useScope()
  const load = useCallback(() => getBrand(domain ?? ''), [domain])
  const brand = useAdminLoad(domain ? load : null)
  const error = domains.error ?? brand.error

  return (
    <Page width="form">
      <PageHeader title={t('admin.section.brand')}>
        {brand.data !== null && <StatusBadge tone={brand.data.source === 'dashboard' ? 'good' : 'neutral'}>{t(SOURCE_TEXT[brand.data.source])}</StatusBadge>}
      </PageHeader>

      {error !== null && (
        <AdminLoadError
          error={error}
          fallback={domains.error !== null ? 'admin.domains.loadFailed' : 'admin.brand.loadFailed'}
          onRetry={domains.error !== null ? domains.reload : brand.reload}
        />
      )}
      {domains.data !== null && domains.data.length === 0 && <EmptyLine>{t('admin.domains.none')}</EmptyLine>}
      {error === null && domain !== null && brand.data === null && <AdminListSkeleton rows={3} />}

      {domain !== null && brand.data !== null && !isNoServer(error) && (
        <BrandForm key={`${domain}-${JSON.stringify(brand.data)}`} domain={domain} brand={brand.data} onSaved={brand.reload} />
      )}
    </Page>
  )
}

function BrandForm({ domain, brand, onSaved }: { domain: string; brand: AdminBrand; onSaved: () => void }) {
  const t = useT()
  const id = useId()
  const notify = useNotify()
  const offlineReason = useOfflineReason()
  const fileInput = useRef<HTMLInputElement>(null)
  const [name, setName] = useState(brand.name)
  const [accent, setAccent] = useState(brand.accent ?? '')
  const [logo, setLogo] = useState<File | null>(null)
  const [removeLogo, setRemoveLogo] = useState(false)
  const [logoError, setLogoError] = useState<string | null>(null)
  const [error, setError] = useState<{ field: 'accent' | 'form'; text: string } | null>(null)
  const [busy, setBusy] = useState(false)
  const [resetOpen, setResetOpen] = useState(false)

  // A picked file previews from memory until it is saved.
  const [logoPreview, setLogoPreview] = useState<string | null>(null)
  useEffect(() => {
    if (logo === null) {
      setLogoPreview(null)
      return
    }
    const url = URL.createObjectURL(logo)
    setLogoPreview(url)
    return () => URL.revokeObjectURL(url)
  }, [logo])

  const shownLogo = logoPreview ?? (removeLogo ? null : brand.logoUrl)
  const accentValid = HEX.test(accent.trim())
  const accentEmpty = accent.trim() === ''
  const hasLogo = shownLogo !== null

  function clearFileInput() {
    if (fileInput.current !== null) fileInput.current.value = ''
  }

  function pickLogo(file: File | undefined) {
    setLogoError(null)
    if (file === undefined) return
    if (!LOGO_TYPES.includes(file.type)) {
      setLogoError(t('admin.brand.logoType'))
      clearFileInput()
      return
    }
    if (file.size > LOGO_MAX_BYTES) {
      setLogoError(t('admin.brand.logoSize'))
      clearFileInput()
      return
    }
    setLogo(file)
    setRemoveLogo(false)
  }

  function dropLogo() {
    setLogo(null)
    setRemoveLogo(brand.logoUrl !== null)
    clearFileInput()
  }

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (!accentValid) {
      setError({ field: 'accent', text: t('admin.brand.accentInvalid') })
      return
    }
    const startedAt = Date.now()
    setBusy(true)
    setError(null)
    try {
      await putBrand(
        domain,
        { name: name.trim(), accent: accent.trim(), radius: brand.radius ?? undefined, removeLogo: removeLogo && logo === null },
        logo ?? undefined,
      )
      notify({ tone: 'success', text: t('admin.brand.saved'), startedAt })
      onSaved()
    } catch (err) {
      setError({ field: 'form', text: adminErrorText(err, 'admin.brand.saveFailed') })
    } finally {
      setBusy(false)
    }
  }

  // Without an accent the preview keeps the theme's own, as the sign-in screen would.
  const previewStyle = (
    accentValid ? { '--primary': accent.trim(), '--primary-foreground': textOn(accent.trim()), '--ring': accent.trim() } : {}
  ) as CSSProperties
  const fromDashboard = brand.source === 'dashboard'

  return (
    <div className="flex flex-col gap-8 @2xl:flex-row @2xl:items-start">
      <form className="flex w-full max-w-sm flex-col gap-5" onSubmit={(event) => void handleSubmit(event)}>
        {error?.field === 'form' && <Notice tone="danger">{error.text}</Notice>}

        <div className="flex flex-col gap-1.5">
          <Label htmlFor={`${id}-name`}>{t('admin.brand.name')}</Label>
          <Input id={`${id}-name`} required autoComplete="off" value={name} onChange={(event) => setName(event.target.value)} />
        </div>

        <div className="flex flex-col gap-1.5">
          <Label htmlFor={`${id}-logo`}>{t('admin.brand.logo')}</Label>
          {/* The browser's own file field can't be styled; it stays for the label and keyboard, out of sight. */}
          <input
            ref={fileInput}
            id={`${id}-logo`}
            type="file"
            accept=".svg,.png,image/svg+xml,image/png"
            className="sr-only"
            aria-invalid={logoError !== null}
            aria-describedby={logoError !== null ? `${id}-logo-error` : `${id}-logo-hint`}
            onChange={(event) => pickLogo(event.target.files?.[0])}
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
              onClick={dropLogo}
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
            {logo !== null ? logo.name : t('admin.brand.logoHint')}
          </p>
          {logoError !== null && (
            <p id={`${id}-logo-error`} role="alert" className="text-sm text-destructive">
              {logoError}
            </p>
          )}
        </div>

        <div className="flex flex-col gap-1.5">
          <Label htmlFor={`${id}-accent`}>{t('admin.brand.accent')}</Label>
          <div className="flex items-center gap-2">
            <span className="relative flex">
              <input
                type="color"
                aria-label={t('admin.brand.accentPicker')}
                value={accentValid ? accent.trim().toLowerCase() : DEFAULT_ACCENT}
                onChange={(event) => setAccent(event.target.value)}
                className={cn('h-8 w-10 shrink-0 cursor-pointer rounded-lg border border-input bg-transparent p-0.5', accentEmpty && 'opacity-0')}
              />
              {/* No accent yet: an empty swatch, so nothing reads as a colour already chosen. */}
              {accentEmpty && <span aria-hidden="true" className="pointer-events-none absolute inset-0 rounded-lg border border-dashed border-input" />}
            </span>
            <Input
              id={`${id}-accent`}
              required
              autoComplete="off"
              spellCheck={false}
              dir="ltr"
              placeholder="#rrggbb"
              className="min-w-0 flex-1 font-mono placeholder:font-sans placeholder:italic"
              value={accent}
              aria-invalid={error?.field === 'accent'}
              aria-describedby={error?.field === 'accent' ? `${id}-accent-error` : undefined}
              onChange={(event) => setAccent(event.target.value)}
            />
          </div>
          {error?.field === 'accent' && (
            <p id={`${id}-accent-error`} role="alert" className="text-sm text-destructive">
              {error.text}
            </p>
          )}
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <UnavailableIf reason={offlineReason}>
            <Button type="submit" disabled={busy}>
              {busy ? t('admin.saving') : t('admin.save')}
            </Button>
          </UnavailableIf>
          <Button
            type="button"
            variant="outline"
            disabled={!fromDashboard}
            aria-describedby={fromDashboard ? undefined : `${id}-file-reason`}
            onClick={() => setResetOpen(true)}
          >
            {t('admin.brand.useFile')}
          </Button>
          {!fromDashboard && (
            <span id={`${id}-file-reason`} className="text-xs text-muted-foreground">
              {t('admin.notFromDashboard')}
            </span>
          )}
        </div>
      </form>

      <BrandPreview name={name.trim() || domain} logoUrl={shownLogo} style={previewStyle} />

      <ConfirmDialog
        open={resetOpen}
        title={t('admin.brand.useFileTitle')}
        confirm={t('admin.brand.useFile')}
        destructive={false}
        failed="admin.brand.resetFailed"
        onConfirm={async () => {
          await deleteBrand(domain)
          onSaved()
        }}
        onClose={() => setResetOpen(false)}
      />
    </div>
  )
}

/**
 * The sign-in screen in miniature, as `AuthShell` draws it: the logo (or the name's mark and the
 * name) above a card whose button, focused field and link are in the accent. Not interactive.
 */
function BrandPreview({ name, logoUrl, style }: { name: string; logoUrl: string | null; style: CSSProperties }) {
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
