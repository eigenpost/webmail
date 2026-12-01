/**
 * The admin app's Brand page, for the domain chosen in the top bar: the name, logo and accent the
 * sign-in screen and webmail show on that domain, with a small sign-in card in that brand, its button
 * and focus ring in the accent. A brand set here wins over the operator file's; "Use the file's
 * brand" drops it.
 */
import { useCallback, useEffect, useId, useState, type FormEvent } from 'react'
import { deleteBrand, getBrand, putBrand } from '@imapio/api'
import type { AdminBrand, AdminSettingSource } from '@imapio/api/types'
import { Button } from '@imapio/ui/components/button'
import { Input } from '@imapio/ui/components/input'
import { AccentField, BrandPreview, LogoField } from '@/brand-fields'
import { accentStyle } from '@/brand-colors'
import { HEX } from '@/brand-colors'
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

  const previewStyle = accentStyle(accent)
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
