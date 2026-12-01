/**
 * The admin app's Brand page, for the domain chosen in the top bar: the name, logo and accent the
 * sign-in screen and webmail show on that domain, with a small sign-in card in that brand, its button
 * and focus ring in the accent. A brand set here wins over the operator file's; "Use the file's
 * brand" drops it.
 */
import { useCallback, useEffect, useId, useState, type CSSProperties, type FormEvent } from 'react'
import { deleteBrand, getBrand, putBrand } from '@imapio/api'
import type { AdminBrand, AdminSettingSource } from '@imapio/api/types'
import { Button } from '@imapio/ui/components/button'
import { Input } from '@imapio/ui/components/input'
import { AccentField, LogoField } from '@/brand-fields'
import { HEX, textOn } from '@/brand-colors'
import { Label } from '@imapio/ui/components/label'
import { Notice } from '@imapio/ui/components/notice'
import { UnavailableIf } from '@imapio/ui/components/unavailable'
import { useNotify } from '@imapio/ui/lib/notify'
import { AdminListSkeleton, AdminLoadError, ConfirmDialog, EmptyLine, Page, PageHeader, StatusBadge } from '@/sections/admin-shared'
import { adminErrorText, isNoServer, useAdminLoad } from '@/use-admin'
import { useDomains, useScope } from '@/scope-state'
import { useOfflineReason } from '@/offline'
import { useT, type TranslationKey } from '@/i18n'

const SOURCE_TEXT: Record<AdminSettingSource, TranslationKey> = {
  dashboard: 'admin.source.dashboard',
  file: 'admin.source.file',
  none: 'admin.source.none',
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
  const hasLogo = shownLogo !== null

  function dropLogo() {
    setLogo(null)
    setRemoveLogo(brand.logoUrl !== null)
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

        <LogoField
          id={id}
          hasLogo={hasLogo}
          fileName={logo?.name ?? null}
          error={logoError}
          onError={setLogoError}
          onPick={(file) => {
            setLogo(file)
            setRemoveLogo(false)
          }}
          onRemove={dropLogo}
        />

        <AccentField
          id={id}
          value={accent}
          error={error?.field === 'accent' ? error.text : null}
          onChange={(value) => {
            setAccent(value)
            if (error?.field === 'accent') setError(null)
          }}
        />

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
