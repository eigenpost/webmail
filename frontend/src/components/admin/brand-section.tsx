/**
 * Settings → Brand, administrators only, for one domain (`?domain=`): the name, logo and accent the
 * sign-in screen and webmail show on that domain, with a small sign-in card in that brand. A brand
 * set here wins over the operator file's; "Use the file's brand" drops it.
 */
import { useCallback, useEffect, useId, useState, type CSSProperties, type FormEvent } from 'react'
import { AdminHeader, AdminListSkeleton, AdminLoadError, DomainPicker } from '@/components/admin/admin-shared'
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@imapio/ui/components/alert-dialog'
import { Button } from '@imapio/ui/components/button'
import { Input } from '@imapio/ui/components/input'
import { Label } from '@imapio/ui/components/label'
import { Notice } from '@imapio/ui/components/notice'
import { UnavailableIf } from '@/components/unavailable'
import { useOfflineReason } from '@/context/connection-context'
import { useNotify } from '@/context/notify-context'
import { adminErrorText, isNoServer, useAdminDomains, useAdminLoad, useDomainParam } from '@/hooks/use-admin'
import { deleteBrand, getBrand, putBrand } from '@/lib/api'
import type { AdminBrand, AdminSettingSource } from '@imapio/api/types'
import { useT, type TranslationKey } from '@/i18n'

const LOGO_MAX_BYTES = 256 * 1024
const LOGO_TYPES = ['image/svg+xml', 'image/png']
const HEX = /^#[0-9a-f]{6}$/i
const DEFAULT_ACCENT = '#171717'

const SOURCE_TEXT: Record<AdminSettingSource, TranslationKey> = {
  dashboard: 'settings.admin.source.dashboard',
  file: 'settings.admin.source.file',
  none: 'settings.admin.source.none',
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
  const domains = useAdminDomains()
  const [domain, setDomain] = useDomainParam(domains.data)
  const load = useCallback(() => getBrand(domain), [domain])
  const brand = useAdminLoad(domain ? load : null)
  const error = domains.error ?? brand.error

  return (
    <div className="flex flex-col gap-6">
      <AdminHeader title="settings.section.brand" />

      {domains.data !== null && <DomainPicker domains={domains.data} value={domain} onChange={setDomain} />}

      {error !== null && (
        <AdminLoadError
          error={error}
          fallback={domains.error !== null ? 'settings.admin.domains.loadFailed' : 'settings.admin.brand.loadFailed'}
          onRetry={domains.error !== null ? domains.reload : brand.reload}
        />
      )}

      {domains.data !== null && domains.data.length === 0 && (
        <p className="text-sm text-muted-foreground">{t('settings.admin.domains.none')}</p>
      )}

      {error === null && (domains.data === null || (domain && brand.data === null)) && <AdminListSkeleton rows={3} />}

      {brand.data !== null && !isNoServer(error) && (
        <BrandForm key={`${domain}-${JSON.stringify(brand.data)}`} domain={domain} brand={brand.data} onSaved={brand.reload} />
      )}
    </div>
  )
}

function BrandForm({ domain, brand, onSaved }: { domain: string; brand: AdminBrand; onSaved: () => void }) {
  const t = useT()
  const id = useId()
  const notify = useNotify()
  const offlineReason = useOfflineReason()
  const [name, setName] = useState(brand.name)
  const [accent, setAccent] = useState(brand.accent ?? '')
  const [logo, setLogo] = useState<File | null>(null)
  const [removeLogo, setRemoveLogo] = useState(false)
  const [logoError, setLogoError] = useState<string | null>(null)
  const [error, setError] = useState<{ field: 'name' | 'accent' | 'form'; text: string } | null>(null)
  const [busy, setBusy] = useState(false)
  const [resetOpen, setResetOpen] = useState(false)
  const [fileKey, setFileKey] = useState(0)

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
  const hasLogo = shownLogo !== null

  function pickLogo(file: File | undefined) {
    setLogoError(null)
    if (file === undefined) return
    if (!LOGO_TYPES.includes(file.type)) {
      setLogoError(t('settings.admin.brand.logoType'))
      setFileKey((key) => key + 1)
      return
    }
    if (file.size > LOGO_MAX_BYTES) {
      setLogoError(t('settings.admin.brand.logoSize'))
      setFileKey((key) => key + 1)
      return
    }
    setLogo(file)
    setRemoveLogo(false)
  }

  function dropLogo() {
    setLogo(null)
    setRemoveLogo(brand.logoUrl !== null)
    setFileKey((key) => key + 1)
  }

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (!accentValid) {
      setError({ field: 'accent', text: t('settings.admin.brand.accentInvalid') })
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
      notify({ tone: 'success', text: t('settings.admin.brand.saved'), startedAt })
      onSaved()
    } catch (err) {
      setError({ field: 'form', text: adminErrorText(err, 'settings.admin.brand.saveFailed') })
    } finally {
      setBusy(false)
    }
  }

  async function applyFileBrand() {
    const startedAt = Date.now()
    try {
      await deleteBrand(domain)
      setResetOpen(false)
      onSaved()
    } catch (err) {
      setResetOpen(false)
      notify({ tone: 'danger', text: adminErrorText(err, 'settings.admin.brand.resetFailed'), startedAt })
    }
  }

  const previewAccent = accentValid ? accent.trim() : DEFAULT_ACCENT
  const previewStyle = {
    '--primary': previewAccent,
    '--primary-foreground': textOn(previewAccent),
  } as CSSProperties

  return (
    <div className="flex flex-col gap-6 lg:flex-row lg:items-start">
      <form className="flex w-full max-w-sm flex-col gap-4" onSubmit={(event) => void handleSubmit(event)}>
        <p className="text-sm text-muted-foreground">{t(SOURCE_TEXT[brand.source])}</p>

        {error?.field === 'form' && <Notice tone="danger">{error.text}</Notice>}

        <div className="flex flex-col gap-1.5">
          <Label htmlFor={`${id}-name`}>{t('settings.admin.brand.name')}</Label>
          <Input id={`${id}-name`} required autoComplete="off" value={name} onChange={(event) => setName(event.target.value)} />
        </div>

        <div className="flex flex-col gap-1.5">
          <Label htmlFor={`${id}-logo`}>{t('settings.admin.brand.logo')}</Label>
          <Input
            key={fileKey}
            id={`${id}-logo`}
            type="file"
            accept=".svg,.png,image/svg+xml,image/png"
            aria-invalid={logoError !== null}
            aria-describedby={logoError !== null ? `${id}-logo-error` : `${id}-logo-hint`}
            onChange={(event) => pickLogo(event.target.files?.[0])}
          />
          <p id={`${id}-logo-hint`} className="text-xs text-muted-foreground">
            {t('settings.admin.brand.logoHint')}
          </p>
          {logoError !== null && (
            <p id={`${id}-logo-error`} role="alert" className="text-sm text-destructive">
              {logoError}
            </p>
          )}
          <Button
            type="button"
            variant="outline"
            size="sm"
            className="self-start"
            disabled={!hasLogo}
            aria-describedby={hasLogo ? undefined : `${id}-no-logo`}
            onClick={dropLogo}
          >
            {t('settings.admin.brand.removeLogo')}
          </Button>
          {!hasLogo && (
            <p id={`${id}-no-logo`} className="text-xs text-muted-foreground">
              {t('settings.admin.brand.noLogo')}
            </p>
          )}
        </div>

        <div className="flex flex-col gap-1.5">
          <Label htmlFor={`${id}-accent`}>{t('settings.admin.brand.accent')}</Label>
          <div className="flex items-center gap-2">
            <input
              type="color"
              aria-label={t('settings.admin.brand.accent')}
              value={accentValid ? accent.trim().toLowerCase() : DEFAULT_ACCENT}
              onChange={(event) => setAccent(event.target.value)}
              className="h-8 w-10 shrink-0 cursor-pointer rounded-lg border border-input bg-transparent p-0.5"
            />
            <Input
              id={`${id}-accent`}
              required
              autoComplete="off"
              spellCheck={false}
              dir="ltr"
              placeholder="#0a66c2"
              className="min-w-0 flex-1 font-mono"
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

        <div className="flex flex-wrap gap-2">
          <UnavailableIf reason={offlineReason}>
            <Button type="submit" disabled={busy}>
              {busy ? t('settings.shared.saving') : t('common.save')}
            </Button>
          </UnavailableIf>
          <Button
            type="button"
            variant="outline"
            disabled={brand.source !== 'dashboard'}
            aria-describedby={brand.source !== 'dashboard' ? `${id}-file-reason` : undefined}
            onClick={() => setResetOpen(true)}
          >
            {t('settings.admin.brand.useFile')}
          </Button>
        </div>
        {brand.source !== 'dashboard' && (
          <p id={`${id}-file-reason`} className="-mt-2 text-xs text-muted-foreground">
            {t('settings.admin.notFromDashboard')}
          </p>
        )}
      </form>

      <BrandPreview name={name.trim() || domain} logoUrl={shownLogo} style={previewStyle} />

      <AlertDialog open={resetOpen} onOpenChange={setResetOpen}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t('settings.admin.brand.useFileTitle')}</AlertDialogTitle>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t('common.cancel')}</AlertDialogCancel>
            <AlertDialogAction onClick={() => void applyFileBrand()}>{t('settings.admin.brand.useFile')}</AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  )
}

/**
 * The sign-in screen in miniature, as `AuthShell` draws it: the logo (or the name's mark and the
 * name) above a card whose button is in the accent. Not interactive.
 */
function BrandPreview({ name, logoUrl, style }: { name: string; logoUrl: string | null; style: CSSProperties }) {
  const t = useT()
  return (
    <figure className="flex w-full max-w-xs flex-col gap-2">
      <figcaption className="text-xs font-medium text-muted-foreground">{t('settings.admin.brand.preview')}</figcaption>
      <div
        aria-hidden="true"
        inert
        style={style}
        className="flex flex-col items-center gap-4 rounded-xl border bg-background p-5 text-foreground"
      >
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
          <span className="h-8 rounded-lg border border-input" />
          <span className="h-8 rounded-lg border border-input" />
          <span className="flex h-8 items-center justify-center rounded-lg bg-primary text-sm font-medium text-primary-foreground">
            {t('auth.actions.signIn')}
          </span>
        </div>
      </div>
    </figure>
  )
}
