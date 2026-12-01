/**
 * The admin app's Brands pages. Brands lists the named designs and what each applies to: web
 * addresses, mail domains and people. A brand opens on its own page (`/brands/:id`, `/brands/new` for a
 * new one): its name, logo and accent with a small sign-in card in that brand, then what it applies
 * to. Making a brand apply to something takes it from any other.
 */
import { useCallback, useEffect, useId, useRef, useState, type FormEvent } from 'react'
import { Link, useNavigate, useParams } from 'react-router'
import { PlusIcon } from 'lucide-react'
import { ApiError, createBrand, deleteBrand, getSettings, listBrands, listUsers, setBrandAssignments, updateBrand } from '@imapio/api'
import type { AdminBrand, AdminBrandAssignments, BrandSurfaces } from '@imapio/api/types'
import { Button } from '@imapio/ui/components/button'
import { Input } from '@imapio/ui/components/input'
import { Label } from '@imapio/ui/components/label'
import {
  Combobox,
  ComboboxChip,
  ComboboxChips,
  ComboboxChipsInput,
  ComboboxContent,
  ComboboxEmpty,
  ComboboxItem,
  ComboboxList,
  ComboboxValue,
} from '@imapio/ui/components/combobox'
import { Notice } from '@imapio/ui/components/notice'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@imapio/ui/components/select'
import { UnavailableIf } from '@imapio/ui/components/unavailable'
import { useNotify } from '@imapio/ui/lib/notify'
import { BrandFileField, ColorField, ModePreview } from '@/brand-fields'
import { DEFAULT_SURFACES, HEX, MIN_TEXT_CONTRAST, contrast, type BrandMode } from '@/brand-colors'
import {
  AdminListSkeleton,
  AdminLoadError,
  ConfirmDialog,
  Disclosure,
  EmptyLine,
  Facts,
  Page,
  PageHeader,
  SectionHeading,
} from '@/sections/admin-shared'
import { DataCell, DataRow, DataTable } from '@/data-table'
import { isHostName } from '@/patterns'
import { adminErrorText, useAdminLoad } from '@/use-admin'
import { useDomains } from '@/domains-state'
import { useAppInfo } from '@/app-info-state'
import { hostOf } from '@/admin-host-rules'
import { useOfflineReason } from '@/offline'
import { useTrailName } from '@/trail'
import { languages, useT, type Translate, type TranslationKey } from '@/i18n'

function brandPath(id: string): string {
  return `/brands/${encodeURIComponent(id)}`
}

const COLUMNS = '@3xl:grid-cols-[minmax(0,1.2fr)_minmax(0,2fr)]'

export function BrandsSection() {
  const t = useT()
  const { data, error, reload } = useAdminLoad(listBrands)
  const offlineReason = useOfflineReason()

  return (
    <Page width="wide">
      <PageHeader title={t('admin.section.brands')} count={data?.length}>
        <UnavailableIf reason={offlineReason}>
          <Button render={<Link to="/brands/new" />} nativeButton={false}>
            <PlusIcon data-icon="inline-start" />
            {t('admin.brands.new')}
          </Button>
        </UnavailableIf>
      </PageHeader>

      {error !== null && <AdminLoadError error={error} fallback="admin.brand.loadFailed" onRetry={reload} />}
      {data === null && error === null && <AdminListSkeleton rows={3} />}
      {data !== null && data.length === 0 && <EmptyLine>{t('admin.brands.none')}</EmptyLine>}
      {data !== null && data.length > 0 && (
        <DataTable label={t('admin.section.brands')} columns={COLUMNS} heads={[t('admin.brand.name'), t('admin.brands.appliesTo')]}>
          {data.map((brand) => (
            <DataRow key={brand.id} columns={COLUMNS}>
              <DataCell kind="main">
                <Link
                  to={brandPath(brand.id)}
                  className="inline-flex min-h-6 max-w-full items-center gap-2 rounded-sm font-medium break-all underline-offset-4 outline-none hover:underline focus-visible:ring-2 focus-visible:ring-ring pointer-coarse:min-h-11"
                >
                  <span aria-hidden="true" className="size-3 shrink-0 rounded-full border" style={{ background: brand.accent ?? 'transparent' }} />
                  {brand.name}
                </Link>
              </DataCell>
              <DataCell label={t('admin.brands.appliesTo')}>
                <AppliesTo brand={brand} />
              </DataCell>
            </DataRow>
          ))}
        </DataTable>
      )}
    </Page>
  )
}

/** What a brand applies to, in one line: "mail.example.com, example.org, 2 people". */
function AppliesTo({ brand }: { brand: AdminBrand }) {
  const t = useT()
  const parts = [...brand.hosts, ...brand.domains]
  if (brand.users.length > 0) parts.push(t('admin.brands.people', { count: brand.users.length }))
  if (parts.length === 0) return <span className="text-muted-foreground">{t('admin.brands.givenToNone')}</span>
  return (
    <span className="block truncate" title={parts.join(', ')}>
      {parts.join(', ')}
    </span>
  )
}

/** One brand's page, or a new brand's. */
export function BrandEditor() {
  const t = useT()
  const { id = '' } = useParams()
  const isNew = id === 'new'
  const { data, error, reload } = useAdminLoad(listBrands)
  const brand = isNew ? null : (data?.find((item) => item.id === id) ?? null)
  useTrailName(brand?.name ?? null)

  return (
    <Page width="form">
      <PageHeader title={isNew ? t('admin.brands.new') : (brand?.name ?? t('admin.section.brands'))} />
      {error !== null && <AdminLoadError error={error} fallback="admin.brand.loadFailed" onRetry={reload} />}
      {!isNew && data === null && error === null && <AdminListSkeleton rows={3} />}
      {!isNew && data !== null && brand === null && (
        <EmptyLine>
          {t('admin.brands.unknown')}{' '}
          <Link to="/brands" className="underline underline-offset-4">
            {t('admin.section.brands')}
          </Link>
        </EmptyLine>
      )}
      {isNew && <DesignForm key="new" brand={null} onSaved={reload} />}
      {brand !== null && (
        <>
          <DesignForm key={`${brand.id}-${JSON.stringify(brand)}`} brand={brand} onSaved={reload} />
          <Assignments key={`${brand.id}-${JSON.stringify([brand.hosts, brand.domains, brand.users])}`} brand={brand} brands={data ?? []} onSaved={reload} />
          <DeleteBrand brand={brand} />
        </>
      )}
    </Page>
  )
}

type SurfaceKey = keyof BrandSurfaces

/** The colours each mode shows at once; the rest fold under More colours. */
const MAIN_COLOURS: ReadonlyArray<{ key: SurfaceKey; label: TranslationKey }> = [
  { key: 'background', label: 'admin.brand.colour.background' },
  { key: 'card', label: 'admin.brand.colour.card' },
  { key: 'sidebar', label: 'admin.brand.colour.sidebar' },
  { key: 'border', label: 'admin.brand.colour.border' },
  { key: 'foreground', label: 'admin.brand.colour.foreground' },
  { key: 'mutedForeground', label: 'admin.brand.colour.mutedForeground' },
]

const MORE_COLOURS: ReadonlyArray<{ key: SurfaceKey; label: TranslationKey }> = [
  { key: 'muted', label: 'admin.brand.colour.muted' },
  { key: 'highlight', label: 'admin.brand.colour.highlight' },
  { key: 'sidebarForeground', label: 'admin.brand.colour.sidebarForeground' },
  { key: 'input', label: 'admin.brand.colour.input' },
]

const ALL_COLOURS = [...MAIN_COLOURS, ...MORE_COLOURS]

const LOGO_HEIGHT = { min: 16, max: 64, standard: 24 }

/** A mode's colours as typed, every key there ('' for the default). */
type Typed = Record<SurfaceKey, string>

function typedFrom(surfaces: BrandSurfaces | null | undefined): Typed {
  const typed = {} as Typed
  for (const { key } of ALL_COLOURS) typed[key] = surfaces?.[key] ?? ''
  return typed
}

/** Exactly what the server takes: each set colour, lower-cased; the unset ones left out. */
function surfacesFrom(typed: Typed): BrandSurfaces {
  const surfaces: BrandSurfaces = {}
  for (const { key } of ALL_COLOURS) {
    const value = typed[key].trim()
    if (value !== '') surfaces[key] = value.toLowerCase()
  }
  return surfaces
}

/** The page and text colours the server judges an unset one by, per mode. */
const CHECK_DEFAULTS: Record<BrandMode, { page: string; text: string }> = {
  light: { page: '#ffffff', text: '#18181b' },
  dark: { page: '#0a0a0a', text: '#fafafa' },
}

/**
 * The first colour that isn't one, or text that doesn't read on what it sits on, as the server checks
 * them: the text and muted text on the page, card and muted, the sidebar text on the sidebar. `null`
 * when all is well.
 */
function colourProblem(typed: Typed, mode: BrandMode, t: Translate): { key: SurfaceKey; text: string } | null {
  for (const { key } of ALL_COLOURS) {
    const value = typed[key].trim()
    if (value !== '' && !HEX.test(value)) return { key, text: t('admin.brand.accentInvalid') }
  }
  const set = (key: SurfaceKey) => typed[key].trim().toLowerCase()
  const content = [set('background') || CHECK_DEFAULTS[mode].page, set('card'), set('muted')]
  const checks: Array<{ key: SurfaceKey; colour: string; on: string[] }> = [
    { key: 'foreground', colour: set('foreground') || CHECK_DEFAULTS[mode].text, on: content },
    { key: 'mutedForeground', colour: set('mutedForeground'), on: content },
    // Unset sidebar text fails only because of the sidebar picked, so it is said there.
    { key: set('sidebarForeground') ? 'sidebarForeground' : 'sidebar', colour: set('sidebarForeground') || CHECK_DEFAULTS[mode].text, on: [set('sidebar')] },
  ]
  for (const check of checks) {
    if (check.colour === '') continue
    const faint = check.on.find((surface) => surface !== '' && contrast(check.colour, surface) < MIN_TEXT_CONTRAST)
    if (faint !== undefined) return { key: check.key, text: t('admin.brand.textFaint', { surface: faint }) }
  }
  return null
}

/** The Language choice for none: the brand suggests no language. */
const NO_LANGUAGE = 'none'

/** The fields a refusal is shown beside; any other shows above the form. */
const PLACED_FIELDS = ['language', 'name', 'accent', 'accentDark', 'logo', 'logoDark', 'icon', 'favicon', 'logoHeight']

/** Where the server's refusal belongs: the field it names, the name when it is taken, else the form. */
function refusedField(err: unknown): string {
  if (!(err instanceof ApiError)) return 'form'
  if (err.code === 'brand_name_taken') return 'name'
  const field = err.field ?? ''
  if (PLACED_FIELDS.includes(field)) return field
  const colour = ALL_COLOURS.some(({ key }) => field === `surfaces.${key}` || field === `surfacesLight.${key}`)
  if (colour) return field
  return 'form'
}

/** The server's refusal of one of a mode's colours, placed as the client's own check would place it. */
function serverColourProblem(error: { field: string; text: string } | null, prefix: 'surfaces' | 'surfacesLight', typed: Typed): { key: SurfaceKey; text: string } | null {
  if (error === null || !error.field.startsWith(`${prefix}.`)) return null
  const key = error.field.slice(prefix.length + 1)
  const found = ALL_COLOURS.find((colour) => colour.key === key)
  if (found === undefined) return null
  if (found.key === 'sidebarForeground' && typed.sidebarForeground.trim() === '') return { key: 'sidebar', text: error.text }
  return { key: found.key, text: error.text }
}

/** A picked file, previewed from memory until it is saved. */
function useFileUrl(file: File | null): string | null {
  const [url, setUrl] = useState<string | null>(null)
  useEffect(() => {
    if (file === null) {
      setUrl(null)
      return
    }
    const next = URL.createObjectURL(file)
    setUrl(next)
    return () => URL.revokeObjectURL(next)
  }, [file])
  return url
}

/** A stored file, a file picked to replace it, or it dropped. */
interface FileChoice {
  file: File | null
  remove: boolean
  error: string | null
}

const NO_CHOICE: FileChoice = { file: null, remove: false, error: null }

/** One mode's column: its logo, its accent and its colours. */
function ModeColumn({
  id,
  mode,
  hasLogo,
  logo,
  logoError,
  onLogo,
  accent,
  accentFallback,
  accentError,
  onAccent,
  typed,
  problem,
  onColour,
}: {
  id: string
  mode: BrandMode
  hasLogo: boolean
  logo: FileChoice
  /** The server's refusal of the saved file, when the picker has none of its own. */
  logoError: string | null
  onLogo: (choice: FileChoice) => void
  accent: string
  /** The swatch while the accent is unset. */
  accentFallback: string
  accentError: string | null
  onAccent: (value: string) => void
  typed: Typed
  problem: { key: SurfaceKey; text: string } | null
  onColour: (key: SurfaceKey, value: string) => void
}) {
  const t = useT()
  const dark = mode === 'dark'
  const colour = ({ key, label }: { key: SurfaceKey; label: TranslationKey }) => (
    <ColorField
      key={key}
      id={`${id}-${mode}-${key}`}
      label={t(label)}
      value={typed[key]}
      fallback={DEFAULT_SURFACES[mode][key]}
      fallbackLabel={t('admin.brand.default')}
      error={problem?.key === key ? problem.text : null}
      onChange={(value) => onColour(key, value)}
    />
  )
  return (
    <section aria-labelledby={`${id}-${mode}`} className="flex min-w-0 flex-col gap-4 rounded-lg border p-4">
      <h3 id={`${id}-${mode}`} className="text-base font-semibold">
        {dark ? t('admin.brand.dark') : t('admin.brand.light')}
      </h3>
      <BrandFileField
        id={`${id}-${mode}`}
        kind="logo"
        label={t('admin.brand.logo')}
        removeLabel={t('admin.brand.removeLogo')}
        hint={t('admin.brand.logoHint')}
        emptyHint={dark ? t('admin.brand.sameAsLight') : t('admin.brand.noLogoHint')}
        hasFile={hasLogo}
        fileName={logo.file?.name ?? null}
        error={logo.error ?? logoError}
        onPick={(file) => onLogo({ file, remove: false, error: null })}
        onError={(error) => onLogo({ ...logo, error })}
        onRemove={() => onLogo({ file: null, remove: true, error: null })}
      />
      <ColorField
        id={`${id}-${mode}-accent`}
        label={t('admin.brand.accent')}
        value={accent}
        fallback={accentFallback}
        fallbackLabel={dark ? t('admin.brand.sameAsLight') : t('admin.brand.default')}
        error={accentError}
        onChange={onAccent}
      />
      <div className="grid gap-4 @lg:grid-cols-2">{MAIN_COLOURS.map(colour)}</div>
      <Disclosure label={t('admin.brand.moreColours')} defaultOpen={MORE_COLOURS.some(({ key }) => typed[key] !== '')}>
        <div className="grid gap-4 pt-2 @lg:grid-cols-2">{MORE_COLOURS.map(colour)}</div>
      </Disclosure>
    </section>
  )
}

/**
 * A brand's design: its name; Light and Dark side by side, each with its logo, accent and colours (the
 * dark ones fall back to the light where unset); the icon and the favicon; the logo's height; and both
 * modes previewed live. A new brand is made on Save and opens on its own page.
 */
function DesignForm({ brand, onSaved }: { brand: AdminBrand | null; onSaved: () => void }) {
  const t = useT()
  const id = useId()
  const notify = useNotify()
  const navigate = useNavigate()
  const offlineReason = useOfflineReason()
  const [name, setName] = useState(brand?.name ?? '')
  const [accent, setAccent] = useState(brand?.accent ?? '')
  const [accentDark, setAccentDark] = useState(brand?.accentDark ?? '')
  const [language, setLanguage] = useState(brand?.language ?? NO_LANGUAGE)
  const [light, setLight] = useState<Typed>(() => typedFrom(brand?.surfacesLight))
  const [dark, setDark] = useState<Typed>(() => typedFrom(brand?.surfaces))
  const [logoHeight, setLogoHeight] = useState(brand?.logoHeight ?? LOGO_HEIGHT.standard)
  const [logo, setLogo] = useState<FileChoice>(NO_CHOICE)
  const [logoDark, setLogoDark] = useState<FileChoice>(NO_CHOICE)
  const [icon, setIcon] = useState<FileChoice>(NO_CHOICE)
  const [favicon, setFavicon] = useState<FileChoice>(NO_CHOICE)
  // A refusal and where it shows: a field's name as the server names it ('name', 'icon',
  // 'surfacesLight.foreground'), or 'form'.
  const [error, setError] = useState<{ field: string; text: string } | null>(null)
  const [busy, setBusy] = useState(false)

  const logoUrl = useFileUrl(logo.file) ?? (logo.remove ? null : (brand?.logoUrl ?? null))
  const logoDarkPicked = useFileUrl(logoDark.file)
  const logoDarkUrl = logoDarkPicked ?? (logoDark.remove ? null : (brand?.logoDarkUrl ?? null))
  const iconUrl = useFileUrl(icon.file) ?? (icon.remove ? null : (brand?.iconUrl ?? null))
  const faviconUrl = useFileUrl(favicon.file) ?? (favicon.remove ? null : (brand?.faviconUrl ?? null))
  const lightProblem = colourProblem(light, 'light', t) ?? serverColourProblem(error, 'surfacesLight', light)
  const darkProblem = colourProblem(dark, 'dark', t) ?? serverColourProblem(error, 'surfaces', dark)
  const fieldError = (field: string) => (error?.field === field ? error.text : null)
  const clearError = (field: string) => {
    if (error !== null && (error.field === field || error.field.startsWith(`${field}.`))) setError(null)
  }
  const shownName = name.trim() || t('admin.section.brands')
  const tabIconUrl = faviconUrl ?? iconUrl ?? '/favicon.svg'
  // A stored code this build doesn't ship still shows, so saving doesn't drop it unseen.
  const languageChoices = [
    { value: NO_LANGUAGE, label: t('admin.brand.noLanguage') },
    ...languages.map((item) => ({ value: item.code, label: item.name })),
    ...(language !== NO_LANGUAGE && !languages.some((item) => item.code === language) ? [{ value: language, label: language }] : []),
  ]

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const trimmed = name.trim()
    if (trimmed === '' || trimmed.length > 64) {
      setError({ field: 'name', text: t('admin.brands.nameNeeded') })
      return
    }
    if (accent.trim() !== '' && !HEX.test(accent.trim())) {
      setError({ field: 'accent', text: t('admin.brand.accentInvalid') })
      return
    }
    if (accentDark.trim() !== '' && !HEX.test(accentDark.trim())) {
      setError({ field: 'accentDark', text: t('admin.brand.accentInvalid') })
      return
    }
    // The colours say what's wrong beside themselves; Save waits until they read.
    if (lightProblem !== null || darkProblem !== null) {
      const at = lightProblem !== null ? `${id}-light-${lightProblem.key}` : `${id}-dark-${darkProblem?.key ?? ''}`
      document.getElementById(at)?.focus()
      return
    }
    const startedAt = Date.now()
    setBusy(true)
    setError(null)
    const fields = {
      name: trimmed,
      accent: accent.trim(),
      accentDark: accentDark.trim(),
      radius: brand?.radius ?? undefined,
      language: language === NO_LANGUAGE ? '' : language,
      logoHeight,
      surfaces: surfacesFrom(dark),
      surfacesLight: surfacesFrom(light),
      removeLogo: logo.remove && logo.file === null,
      removeLogoDark: logoDark.remove && logoDark.file === null,
      removeIcon: icon.remove && icon.file === null,
      removeFavicon: favicon.remove && favicon.file === null,
    }
    const files = {
      logo: logo.file ?? undefined,
      logoDark: logoDark.file ?? undefined,
      icon: icon.file ?? undefined,
      favicon: favicon.file ?? undefined,
    }
    try {
      if (brand === null) {
        const made = await createBrand(fields, files)
        notify({ tone: 'success', text: t('admin.brand.saved'), startedAt })
        onSaved()
        void navigate(brandPath(made.id), { replace: true })
      } else {
        await updateBrand(brand.id, fields, files)
        notify({ tone: 'success', text: t('admin.brand.saved'), startedAt })
        onSaved()
      }
    } catch (err) {
      setError({ field: refusedField(err), text: adminErrorText(err, 'admin.brand.saveFailed') })
    } finally {
      setBusy(false)
    }
  }

  return (
    <section aria-labelledby="brand-design" className="flex flex-col gap-4">
      <SectionHeading id="brand-design" title={t('admin.brands.design')} />
      <form noValidate className="@container flex flex-col gap-6" onSubmit={(event) => void handleSubmit(event)}>
        {error?.field === 'form' && <Notice tone="danger">{error.text}</Notice>}
        <div className="flex max-w-sm flex-col gap-1.5">
          <Label htmlFor={`${id}-name`}>{t('admin.brand.name')}</Label>
          <Input
            id={`${id}-name`}
            required
            maxLength={64}
            autoComplete="off"
            value={name}
            aria-invalid={error?.field === 'name' || undefined}
            aria-describedby={error?.field === 'name' ? `${id}-name-error` : undefined}
            onChange={(event) => {
              setName(event.target.value)
              if (error?.field === 'name') setError(null)
            }}
          />
          {error?.field === 'name' && (
            <p id={`${id}-name-error`} role="alert" className="text-sm text-destructive">
              {error.text}
            </p>
          )}
        </div>

        <div className="flex max-w-sm flex-col gap-1.5">
          <Label htmlFor={`${id}-language`}>{t('admin.brand.language')}</Label>
          <Select
            value={language}
            items={languageChoices}
            onValueChange={(value) => {
              setLanguage(value ?? NO_LANGUAGE)
              clearError('language')
            }}
          >
            <SelectTrigger
              id={`${id}-language`}
              className="w-full"
              aria-invalid={fieldError('language') !== null || undefined}
              aria-describedby={fieldError('language') !== null ? `${id}-language-error` : undefined}
            >
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {languageChoices.map((item) => (
                <SelectItem key={item.value} value={item.value}>
                  {item.label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
          {fieldError('language') !== null && (
            <p id={`${id}-language-error`} role="alert" className="text-sm text-destructive">
              {fieldError('language')}
            </p>
          )}
        </div>

        <div className="grid gap-4 @3xl:grid-cols-2">
          <ModeColumn
            id={id}
            mode="light"
            hasLogo={logoUrl !== null}
            logo={logo}
            logoError={fieldError('logo')}
            onLogo={(choice) => {
              setLogo(choice)
              clearError('logo')
            }}
            accent={accent}
            accentFallback={DEFAULT_SURFACES.light.highlight}
            accentError={fieldError('accent')}
            onAccent={(value) => {
              setAccent(value)
              if (error?.field === 'accent') setError(null)
            }}
            typed={light}
            problem={lightProblem}
            onColour={(key, value) => {
              setLight((previous) => ({ ...previous, [key]: value }))
              clearError('surfacesLight')
            }}
          />
          <ModeColumn
            id={id}
            mode="dark"
            hasLogo={logoDarkPicked !== null || (!logoDark.remove && brand?.logoDarkUrl != null)}
            logo={logoDark}
            logoError={fieldError('logoDark')}
            onLogo={(choice) => {
              setLogoDark(choice)
              clearError('logoDark')
            }}
            accent={accentDark}
            accentFallback={HEX.test(accent.trim()) ? accent.trim().toLowerCase() : DEFAULT_SURFACES.dark.highlight}
            accentError={fieldError('accentDark')}
            onAccent={(value) => {
              setAccentDark(value)
              if (error?.field === 'accentDark') setError(null)
            }}
            typed={dark}
            problem={darkProblem}
            onColour={(key, value) => {
              setDark((previous) => ({ ...previous, [key]: value }))
              clearError('surfaces')
            }}
          />
        </div>

        <div className="grid gap-6 @3xl:grid-cols-3">
          <BrandFileField
            id={id}
            kind="icon"
            label={t('admin.brand.icon')}
            removeLabel={t('admin.brand.removeIcon')}
            hint={t('admin.brand.iconRule')}
            emptyHint={t('admin.brand.noIconHint')}
            hasFile={iconUrl !== null}
            fileName={icon.file?.name ?? null}
            error={icon.error ?? fieldError('icon')}
            onPick={(file) => {
              setIcon({ file, remove: false, error: null })
              clearError('icon')
            }}
            onError={(problem) => setIcon((previous) => ({ ...previous, error: problem }))}
            onRemove={() => {
              setIcon({ file: null, remove: true, error: null })
              clearError('icon')
            }}
          />
          <BrandFileField
            id={id}
            kind="favicon"
            label={t('admin.brand.favicon')}
            removeLabel={t('admin.brand.removeFavicon')}
            hint={t('admin.brand.faviconRule')}
            emptyHint={t('admin.brand.noFaviconHint')}
            hasFile={faviconUrl !== null}
            fileName={favicon.file?.name ?? null}
            error={favicon.error ?? fieldError('favicon')}
            onPick={(file) => {
              setFavicon({ file, remove: false, error: null })
              clearError('favicon')
            }}
            onError={(problem) => setFavicon((previous) => ({ ...previous, error: problem }))}
            onRemove={() => {
              setFavicon({ file: null, remove: true, error: null })
              clearError('favicon')
            }}
          />
          <div className="flex flex-col gap-1.5">
            <div className="flex items-baseline justify-between gap-2">
              <Label htmlFor={`${id}-logo-height`}>{t('admin.brand.logoHeight')}</Label>
              <output htmlFor={`${id}-logo-height`} className="text-sm tabular-nums">
                {t('admin.brand.pixels', { count: logoHeight })}
              </output>
            </div>
            <input
              id={`${id}-logo-height`}
              type="range"
              min={LOGO_HEIGHT.min}
              max={LOGO_HEIGHT.max}
              step={1}
              value={logoHeight}
              className="w-full accent-primary pointer-coarse:h-11"
              aria-invalid={fieldError('logoHeight') !== null || undefined}
              aria-describedby={fieldError('logoHeight') !== null ? `${id}-logo-height-error` : undefined}
              onChange={(event) => {
                setLogoHeight(Number(event.target.value))
                clearError('logoHeight')
              }}
            />
            {fieldError('logoHeight') !== null && (
              <p id={`${id}-logo-height-error`} role="alert" className="text-sm text-destructive">
                {fieldError('logoHeight')}
              </p>
            )}
          </div>
        </div>

        <div className="grid gap-4 @3xl:grid-cols-2">
          <ModePreview
            mode="light"
            name={shownName}
            logoUrl={logoUrl}
            iconUrl={iconUrl}
            tabIconUrl={tabIconUrl}
            logoHeight={logoHeight}
            accent={accent}
            surfaces={surfacesFrom(light)}
          />
          <ModePreview
            mode="dark"
            name={shownName}
            logoUrl={logoDarkUrl ?? logoUrl}
            iconUrl={iconUrl}
            tabIconUrl={tabIconUrl}
            logoHeight={logoHeight}
            accent={accentDark.trim() || accent}
            surfaces={surfacesFrom(dark)}
          />
        </div>

        <div>
          <UnavailableIf reason={offlineReason}>
            <Button type="submit" disabled={busy}>
              {busy ? t('admin.saving') : brand === null ? t('admin.brands.create') : t('admin.save')}
            </Button>
          </UnavailableIf>
        </div>
      </form>
    </section>
  )
}

/**
 * Chips picked in a searchable list, each with its own Remove: web addresses, mail domains, people.
 * With `accepts`, a typed value it takes is offered too, for a name the list doesn't know yet.
 */
function ChipPicker({
  label,
  values,
  choices,
  accepts,
  onChange,
  disabled,
}: {
  label: string
  values: readonly string[]
  choices: readonly string[]
  accepts?: (typed: string) => boolean
  onChange: (values: string[]) => void
  disabled?: boolean
}) {
  const t = useT()
  const id = useId()
  const anchor = useRef<HTMLDivElement>(null)
  const [query, setQuery] = useState('')
  const typed = query.trim().toLowerCase()
  const offered = accepts !== undefined && typed !== '' && accepts(typed) && !choices.includes(typed) && !values.includes(typed) ? [typed] : []
  return (
    <div className="flex max-w-xl flex-col gap-1.5">
      <Label htmlFor={`${id}-input`}>{label}</Label>
      <Combobox
        multiple
        items={[...offered, ...choices]}
        value={[...values]}
        disabled={disabled}
        inputValue={query}
        onInputValueChange={setQuery}
        onValueChange={(next: string[]) => {
          onChange(next)
          setQuery('')
        }}
      >
        <ComboboxChips ref={anchor}>
          <ComboboxValue>
            {(selected: string[]) => (
              <>
                {selected.map((value) => (
                  <ComboboxChip key={value}>
                    <span dir="ltr" className="font-mono">
                      {value}
                    </span>
                  </ComboboxChip>
                ))}
                <ComboboxChipsInput id={`${id}-input`} dir="ltr" autoComplete="off" spellCheck={false} placeholder={selected.length === 0 ? t('admin.brands.add') : undefined} />
              </>
            )}
          </ComboboxValue>
        </ComboboxChips>
        <ComboboxContent anchor={anchor}>
          <ComboboxEmpty>{t('admin.noMatch')}</ComboboxEmpty>
          <ComboboxList>
            {(item: string) => (
              <ComboboxItem key={item} value={item}>
                <span dir="ltr" className="min-w-0 truncate">
                  {item}
                </span>
              </ComboboxItem>
            )}
          </ComboboxList>
        </ComboboxContent>
      </Combobox>
    </div>
  )
}

/** What the brand applies to; saving takes each item from any brand that had it. */
function Assignments({ brand, brands, onSaved }: { brand: AdminBrand; brands: readonly AdminBrand[]; onSaved: () => void }) {
  const t = useT()
  const notify = useNotify()
  const offlineReason = useOfflineReason()
  const domains = useDomains()
  const app = useAppInfo()
  const settings = useAdminLoad(getSettings)
  const loadUsers = useCallback(() => listUsers(), [])
  const users = useAdminLoad(loadUsers)
  const initial: AdminBrandAssignments = { hosts: brand.hosts, domains: brand.domains, users: brand.users }
  const [value, setValue] = useState<AdminBrandAssignments>(initial)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const dirty = JSON.stringify(value) !== JSON.stringify(initial)

  // Items another dashboard brand has now, which saving moves here.
  const elsewhere = brands
    .filter((other) => other.id !== brand.id)
    .flatMap((other) =>
      [...other.hosts, ...other.domains, ...other.users]
        .filter((item) => !initial.hosts.includes(item) && !initial.domains.includes(item) && !initial.users.includes(item))
        .filter((item) => value.hosts.includes(item) || value.domains.includes(item) || value.users.includes(item))
        .map((item) => ({ item, from: other.name })),
    )

  async function save() {
    const startedAt = Date.now()
    setBusy(true)
    setError(null)
    try {
      await setBrandAssignments(brand.id, value)
      notify({ tone: 'success', text: t('admin.brand.saved'), startedAt })
      onSaved()
    } catch (err) {
      setError(adminErrorText(err, 'admin.brand.saveFailed'))
    } finally {
      setBusy(false)
    }
  }

  // The webmail's own address and every address a brand applies to: the hosts this install knows.
  const webmailHosts = [hostOf(app?.webmailUrl), hostOf(settings.data?.webmail.value.url)].filter((host) => host !== null)
  const hostChoices = [...new Set([...webmailHosts, ...brands.flatMap((other) => other.hosts), ...value.hosts])].sort()
  const domainChoices = [...new Set([...(domains.data ?? []).map((item) => item.domain), ...value.domains])].sort()
  const userChoices = [...new Set([...(users.data ?? []).map((item) => item.address.toLowerCase()), ...value.users])].sort()

  return (
    <section aria-labelledby="brand-given" className="flex flex-col gap-4">
      <SectionHeading id="brand-given" title={t('admin.brands.appliesTo')} />
      <ChipPicker
        label={t('admin.brands.hosts')}
        values={value.hosts}
        choices={hostChoices}
        accepts={isHostName}
        disabled={busy}
        onChange={(hosts) => setValue({ ...value, hosts })}
      />
      <ChipPicker label={t('admin.brands.domains')} values={value.domains} choices={domainChoices} disabled={busy} onChange={(next) => setValue({ ...value, domains: next })} />
      <ChipPicker label={t('admin.brands.users')} values={value.users} choices={userChoices} disabled={busy || users.data === null} onChange={(next) => setValue({ ...value, users: next })} />
      {users.error !== null && <p className="text-xs text-destructive">{adminErrorText(users.error, 'admin.users.loadFailed')}</p>}
      {elsewhere.length > 0 && (
        <Facts items={elsewhere.map((entry) => ({ label: entry.item, value: t('admin.brands.nowUses', { brand: entry.from }) }))} />
      )}
      {error !== null && <Notice tone="danger">{error}</Notice>}
      <div>
        <UnavailableIf reason={offlineReason}>
          <Button type="button" disabled={busy || !dirty} onClick={() => void save()}>
            {busy ? t('admin.saving') : t('admin.save')}
          </Button>
        </UnavailableIf>
      </div>
    </section>
  )
}

function DeleteBrand({ brand }: { brand: AdminBrand }) {
  const t = useT()
  const navigate = useNavigate()
  const offlineReason = useOfflineReason()
  const [open, setOpen] = useState(false)
  return (
    <div className="border-t pt-6">
      <UnavailableIf reason={offlineReason}>
        <Button type="button" variant="outline" className="text-destructive hover:text-destructive" onClick={() => setOpen(true)}>
          {t('admin.brands.delete')}
        </Button>
      </UnavailableIf>
      <ConfirmDialog
        open={open}
        title={t('admin.brands.deleteTitle', { name: brand.name })}
        confirm={t('admin.brands.delete')}
        failed="admin.brands.deleteFailed"
        onConfirm={async () => {
          await deleteBrand(brand.id)
          void navigate('/brands', { replace: true })
        }}
        onClose={() => setOpen(false)}
      />
    </div>
  )
}
