/** The brand of the administrator's domain: name, logo and accent, or skipped for the default look. */
import { useCallback, useEffect, useId, useState, type FormEvent } from 'react'
import { getBrand, putBrand } from '@imapio/api'
import type { AdminBrand } from '@imapio/api/types'
import { Button } from '@imapio/ui/components/button'
import { Input } from '@imapio/ui/components/input'
import { Label } from '@imapio/ui/components/label'
import { Notice } from '@imapio/ui/components/notice'
import { AccentField, LogoField } from '@/brand-fields'
import { HEX } from '@/brand-colors'
import { domainOf } from '@/patterns'
import { SetupActions, SetupShell } from '@/setup/setup-shell'
import { StepSkeleton } from '@/setup/setup-load'
import { setupErrorText } from '@/setup/setup-errors'
import { useAdminLoad } from '@/use-admin'
import { useT } from '@/i18n'

export function BrandStep({ address, onDone, onBack }: { address: string | null; onDone: () => void; onBack: () => void }) {
  const t = useT()
  const domain = address === null ? null : domainOf(address)
  const load = useCallback(() => getBrand(domain ?? ''), [domain])
  const brand = useAdminLoad(domain ? load : null)
  // A brand that can't be loaded starts empty: the step can still be filled in or skipped.
  const settled = brand.data !== null || brand.error !== null
  return (
    <SetupShell screen="brand" title={t('admin.setup.brand.title')}>
      {domain === null || !settled ? (
        <StepSkeleton />
      ) : (
        <BrandForm domain={domain} brand={brand.data} onDone={onDone} onBack={onBack} />
      )}
    </SetupShell>
  )
}

function BrandForm({ domain, brand, onDone, onBack }: { domain: string; brand: AdminBrand | null; onDone: () => void; onBack: () => void }) {
  const t = useT()
  const id = useId()
  const [name, setName] = useState(brand?.name ?? '')
  const [accent, setAccent] = useState(brand?.accent ?? '')
  const [logo, setLogo] = useState<File | null>(null)
  const [logoError, setLogoError] = useState<string | null>(null)
  const [error, setError] = useState<{ field: 'name' | 'accent' | 'form'; text: string } | null>(null)
  const [busy, setBusy] = useState(false)

  // A picked logo shows beside its field until saved.
  const [preview, setPreview] = useState<string | null>(null)
  useEffect(() => {
    if (logo === null) {
      setPreview(null)
      return
    }
    const url = URL.createObjectURL(logo)
    setPreview(url)
    return () => URL.revokeObjectURL(url)
  }, [logo])
  const shownLogo = preview ?? brand?.logoUrl ?? null

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (name.trim() === '') {
      setError({ field: 'name', text: t('admin.setup.brand.nameNeeded') })
      return
    }
    if (!HEX.test(accent.trim())) {
      setError({ field: 'accent', text: t('admin.brand.accentInvalid') })
      return
    }
    setBusy(true)
    setError(null)
    try {
      await putBrand(domain, { name: name.trim(), accent: accent.trim() }, logo ?? undefined)
      onDone()
    } catch (err) {
      setError({ field: 'form', text: setupErrorText(err, 'admin.brand.saveFailed') })
    } finally {
      setBusy(false)
    }
  }

  return (
    <form className="flex flex-col gap-4" noValidate onSubmit={(event) => void handleSubmit(event)}>
      {error?.field === 'form' && <Notice tone="danger">{error.text}</Notice>}
      <div className="flex flex-col gap-1.5">
        <Label htmlFor={`${id}-name`}>{t('admin.brand.name')}</Label>
        <Input
          id={`${id}-name`}
          autoFocus
          autoComplete="organization"
          value={name}
          aria-invalid={error?.field === 'name'}
          aria-describedby={error?.field === 'name' ? `${id}-name-error` : undefined}
          onChange={(event) => setName(event.target.value)}
        />
        {error?.field === 'name' && (
          <p id={`${id}-name-error`} role="alert" className="text-sm text-destructive">
            {error.text}
          </p>
        )}
      </div>
      <div className="flex items-start gap-3">
        <div className="min-w-0 flex-1">
          <LogoField
            id={id}
            hasLogo={logo !== null}
            fileName={logo?.name ?? null}
            error={logoError}
            onError={setLogoError}
            onPick={setLogo}
            onRemove={() => setLogo(null)}
          />
        </div>
        {shownLogo !== null && (
          <img src={shownLogo} alt="" className="mt-6 h-8 w-auto max-w-24 shrink-0 rounded-md border bg-background object-contain p-1" />
        )}
      </div>
      <AccentField
        id={id}
        value={accent}
        error={error?.field === 'accent' ? error.text : null}
        onChange={(value) => {
          setAccent(value)
          if (error?.field === 'accent') setError(null)
        }}
      />
      <SetupActions
        back={
          <Button type="button" variant="ghost" disabled={busy} onClick={onBack}>
            {t('admin.setup.back')}
          </Button>
        }
      >
        <Button type="button" variant="outline" disabled={busy} onClick={onDone}>
          {t('admin.setup.skip')}
        </Button>
        <Button type="submit" disabled={busy}>
          {busy ? t('admin.saving') : t('admin.setup.continue')}
        </Button>
      </SetupActions>
    </form>
  )
}
