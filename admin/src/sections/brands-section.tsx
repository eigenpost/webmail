/**
 * The admin app's Brands pages. Brands lists the named designs, each with its mark and how many web
 * addresses, mail domains and people it applies to. A brand opens on its own page (`/brands/:id`,
 * `/brands/new` for a new one): who it is (name, logo, accent) and what it applies to, always shown;
 * dark mode, icons, custom colours and the language folded until wanted; a live preview beside it. One
 * Save keeps all of it. Making a brand apply to something takes it from any other.
 */
import { useCallback, useEffect, useId, useRef, useState, type FormEvent, type ReactNode } from 'react'
import { Link, useLocation, useNavigate, useParams } from 'react-router'
import { PlusIcon } from 'lucide-react'
import { ApiError, createBrand, deleteBrand, getSettings, listBrands, listUsers, setBrandAssignments, updateBrand } from '@imapio/api'
import type { AdminBrand, AdminBrandAssignments, AdminBrandFields, AdminBrandFiles, BrandSurfaces } from '@imapio/api/types'
import { Button } from '@imapio/ui/components/button'
import { Card, CardContent } from '@imapio/ui/components/card'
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
import { DropdownMenuItem, DropdownMenuSeparator } from '@imapio/ui/components/dropdown-menu'
import { Notice } from '@imapio/ui/components/notice'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@imapio/ui/components/select'
import { UnavailableIf } from '@imapio/ui/components/unavailable'
import { useNotify } from '@imapio/ui/lib/notify'
import { cn } from '@imapio/ui/lib/utils'
import { BrandCard, BrandFileField, ColourField, FoldCard, ModePreview, type PreviewPage } from '@/brand-fields'
import { DEFAULT_RADIUS, DEFAULT_SURFACES, HEX, MIN_TEXT_CONTRAST, accentReads, contrast, paletteFor, textOn, type BrandMode, type SurfaceKey } from '@/brand-colors'
import { AdminListSkeleton, AdminLoadError, ConfirmDialog, EmptyLine, Page, PageHeader, Segmented } from '@/sections/admin-shared'
import { DataCell, DataRow, DataTable, RowMenu } from '@/data-table'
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
                  className="inline-flex min-h-6 max-w-full items-center gap-2.5 rounded-sm font-medium break-all underline-offset-4 outline-none hover:underline focus-visible:ring-2 focus-visible:ring-ring pointer-coarse:min-h-11"
                >
                  <BrandThumb brand={brand} />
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

/** A brand's mark in the list: its icon, else its logo, else its first letter on its accent. */
function BrandThumb({ brand }: { brand: AdminBrand }) {
  const src = brand.iconUrl ?? brand.logoUrl
  if (src !== null) {
    return (
      <span aria-hidden="true" className="flex h-7 w-12 shrink-0 items-center justify-center overflow-hidden rounded-md border bg-background p-0.5">
        <img src={src} alt="" className="max-h-full max-w-full object-contain" />
      </span>
    )
  }
  const accent = brand.accent !== null && HEX.test(brand.accent) ? brand.accent : null
  return (
    <span
      aria-hidden="true"
      className={cn('flex h-7 w-12 shrink-0 items-center justify-center rounded-md border text-xs font-semibold', accent === null && 'bg-muted text-muted-foreground')}
      style={accent === null ? undefined : { background: accent, color: textOn(accent) }}
    >
      {brand.name.charAt(0).toUpperCase()}
    </span>
  )
}

/** What a brand applies to, by kind: "2 addresses · 1 domain · 3 people". */
function AppliesTo({ brand }: { brand: AdminBrand }) {
  const t = useT()
  const parts: string[] = []
  if (brand.hosts.length > 0) parts.push(t('admin.brands.addressCount', { count: brand.hosts.length }))
  if (brand.domains.length > 0) parts.push(t('admin.brands.domainCount', { count: brand.domains.length }))
  if (brand.users.length > 0) parts.push(t('admin.brands.people', { count: brand.users.length }))
  if (parts.length === 0) return <span className="text-muted-foreground">{t('admin.brands.givenToNone')}</span>
  const all = [...brand.hosts, ...brand.domains, ...brand.users].join(', ')
  return (
    <span className="block truncate" title={all}>
      {parts.join(' · ')}
    </span>
  )
}

/** One brand's page, a new brand's, or a copy of one (`/brands/new` with the brand to copy in its state). */
export function BrandEditor() {
  const t = useT()
  const { id = '' } = useParams()
  const location = useLocation()
  const isNew = id === 'new'
  const copyOf = isNew ? copyOfState(location.state) : null
  const { data, error, reload } = useAdminLoad(listBrands)
  const brand = isNew ? null : (data?.find((item) => item.id === id) ?? null)
  const copy = copyOf === null ? null : (data?.find((item) => item.id === copyOf) ?? null)
  const waiting = (!isNew || copyOf !== null) && data === null
  useTrailName(brand?.name ?? null)

  return (
    <Page width="wide">
      {error !== null && <AdminLoadError error={error} fallback="admin.brand.loadFailed" onRetry={reload} />}
      {waiting && error === null && <AdminListSkeleton rows={3} />}
      {!isNew && data !== null && brand === null && (
        <EmptyLine>
          {t('admin.brands.unknown')}{' '}
          <Link to="/brands" className="underline underline-offset-4">
            {t('admin.section.brands')}
          </Link>
        </EmptyLine>
      )}
      {isNew && !waiting && <BrandForm key={`new-${copy?.id ?? ''}`} brand={null} copy={copy} brands={data ?? []} onSaved={reload} />}
      {brand !== null && <BrandForm key={`${brand.id}-${JSON.stringify(brand)}`} brand={brand} copy={null} brands={data ?? []} onSaved={reload} />}
    </Page>
  )
}

function copyOfState(state: unknown): string | null {
  if (typeof state !== 'object' || state === null || !('copyOf' in state)) return null
  return typeof state.copyOf === 'string' ? state.copyOf : null
}

/** The colours in the order the page lists them, with their plain names. */
const COLOURS: ReadonlyArray<{ key: SurfaceKey; label: TranslationKey }> = [
  { key: 'background', label: 'admin.brand.colour.background' },
  { key: 'card', label: 'admin.brand.colour.card' },
  { key: 'sidebar', label: 'admin.brand.colour.sidebar' },
  { key: 'border', label: 'admin.brand.colour.border' },
  { key: 'foreground', label: 'admin.brand.colour.foreground' },
  { key: 'mutedForeground', label: 'admin.brand.colour.mutedForeground' },
  { key: 'muted', label: 'admin.brand.colour.muted' },
  { key: 'highlight', label: 'admin.brand.colour.highlight' },
  { key: 'sidebarForeground', label: 'admin.brand.colour.sidebarForeground' },
  { key: 'input', label: 'admin.brand.colour.input' },
]

const LOGO_HEIGHT = { min: 16, max: 64, stored: 24 }

/** A new brand's logo height: taller than the server's default, which is small for a wordmark. */
const NEW_LOGO_HEIGHT = 32

/** The Language choice for none: visitors keep their own choice. */
const NO_LANGUAGE = 'none'

/** A mode's colours as typed, every key there ('' for the default). */
type Typed = Record<SurfaceKey, string>

function typedFrom(surfaces: BrandSurfaces | null | undefined): Typed {
  const typed = {} as Typed
  for (const { key } of COLOURS) typed[key] = surfaces?.[key] ?? ''
  return typed
}

const NO_COLOURS = typedFrom(null)

/** Exactly what the server takes: each set colour, lower-cased; the unset ones left out. */
function surfacesFrom(typed: Typed, logoBackground = ''): BrandSurfaces {
  const surfaces: BrandSurfaces = {}
  for (const { key } of COLOURS) {
    const value = typed[key].trim()
    if (value !== '') surfaces[key] = value.toLowerCase()
  }
  if (logoBackground.trim() !== '') surfaces.logoBackground = logoBackground.trim().toLowerCase()
  return surfaces
}

/** A logo background as the preview draws it: the colour when it is one, else no plate. */
function plateColour(value: string): string | null {
  const typed = value.trim()
  return HEX.test(typed) ? typed.toLowerCase() : null
}

const anySet = (typed: Typed) => COLOURS.some(({ key }) => typed[key].trim() !== '')

/** The page and text colours the server judges an unset one by, per mode. */
const CHECK_DEFAULTS: Record<BrandMode, { page: string; text: string }> = {
  light: { page: '#ffffff', text: '#18181b' },
  dark: { page: '#0a0a0a', text: '#fafafa' },
}

type Problem = { key: SurfaceKey; text: string }

/**
 * The first colour that isn't one, or text that doesn't read on what it sits on, as the server checks
 * them: the text and secondary text on the page, panels and subtle fill, the sidebar text on the
 * sidebar. `null` when all is well.
 */
function colourProblem(typed: Typed, mode: BrandMode, t: Translate): Problem | null {
  for (const { key } of COLOURS) {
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

/** A refusal and where it shows: a field's name as the server names it ('name', 'icon', 'surfacesLight.foreground', 'users'), or 'form'. */
type Refusal = { field: string; text: string }

/** The design's fields a refusal is shown beside; any other shows above the form. */
const DESIGN_FIELDS = ['language', 'name', 'accent', 'accentDark', 'logo', 'logoDark', 'icon', 'favicon', 'logoHeight']

/** Where the server's refusal of the design belongs: the field it names, the name when it is taken, else the form. */
function designRefusal(err: unknown): string {
  if (!(err instanceof ApiError)) return 'form'
  if (err.code === 'brand_name_taken') return 'name'
  const field = err.field ?? ''
  if (DESIGN_FIELDS.includes(field)) return field
  if (COLOURS.some(({ key }) => field === `surfaces.${key}` || field === `surfacesLight.${key}`)) return field
  if (field === 'surfaces.logoBackground' || field === 'surfacesLight.logoBackground') return field
  return 'form'
}

/** Where the server's refusal of what the brand applies to belongs: its list, else under the lists. */
function assignmentRefusal(err: unknown): string {
  const field = err instanceof ApiError ? err.field : undefined
  return field === 'hosts' || field === 'domains' || field === 'users' ? field : 'assignments'
}

/** The server's refusal of one of a mode's colours, placed as the client's own check would place it. */
function serverColourProblem(error: Refusal | null, prefix: 'surfaces' | 'surfacesLight', typed: Typed): Problem | null {
  if (error === null || !error.field.startsWith(`${prefix}.`)) return null
  const key = error.field.slice(prefix.length + 1)
  const found = COLOURS.find((colour) => colour.key === key)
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

type FileKey = 'logo' | 'logoDark' | 'icon' | 'favicon'

/** A copied brand's stored file, fetched so it can be sent with the copy. */
async function storedFile(url: string, name: string): Promise<File> {
  const response = await fetch(url)
  if (!response.ok) throw new Error(`${response.status}`)
  const blob = await response.blob()
  return new File([blob], name, { type: blob.type })
}

/** Leaving with unsaved changes asks first: closing the tab, and following a link inside the app. */
function useLeaveGuard(dirty: boolean, onLink: (to: string) => void) {
  const onLinkRef = useRef(onLink)
  useEffect(() => {
    onLinkRef.current = onLink
  })
  useEffect(() => {
    if (!dirty) return
    function beforeUnload(event: BeforeUnloadEvent) {
      event.preventDefault()
    }
    function click(event: MouseEvent) {
      if (event.defaultPrevented || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return
      const anchor = event.target instanceof Element ? event.target.closest('a[href]') : null
      if (!(anchor instanceof HTMLAnchorElement) || anchor.target === '_blank' || anchor.hasAttribute('download')) return
      const url = new URL(anchor.href)
      if (url.origin !== window.location.origin) return
      if (url.pathname === window.location.pathname && url.search === window.location.search) return
      // Caught before the router sees it; the dialog follows the link if asked to.
      event.preventDefault()
      event.stopPropagation()
      onLinkRef.current(url.pathname + url.search + url.hash)
    }
    window.addEventListener('beforeunload', beforeUnload)
    document.addEventListener('click', click, true)
    return () => {
      window.removeEventListener('beforeunload', beforeUnload)
      document.removeEventListener('click', click, true)
    }
  }, [dirty])
}

type Fold = 'dark' | 'icons' | 'colours' | 'more'

/**
 * A brand's page: its name as the title with Save and the brand's menu; who it is and what it applies
 * to; then dark mode, icons, custom colours and more, folded; and the preview beside it (above it,
 * folded, on a narrow screen). A new brand is made on Save, given what it applies to, and opens on its
 * own page.
 */
function BrandForm({
  brand,
  copy,
  brands,
  onSaved,
}: {
  brand: AdminBrand | null
  /** The brand a new one starts as a copy of. */
  copy: AdminBrand | null
  brands: readonly AdminBrand[]
  onSaved: () => void
}) {
  const t = useT()
  const id = useId()
  const formId = `${id}-form`
  const notify = useNotify()
  const navigate = useNavigate()
  const offlineReason = useOfflineReason()
  const base = brand ?? copy

  const [name, setName] = useState(brand?.name ?? (copy === null ? '' : t('admin.brands.copyName', { name: copy.name })))
  const [accent, setAccent] = useState(base?.accent ?? '')
  const [accentDark, setAccentDark] = useState(base?.accentDark ?? '')
  const [language, setLanguage] = useState(base?.language ?? NO_LANGUAGE)
  const [light, setLight] = useState<Typed>(() => typedFrom(base?.surfacesLight))
  const [dark, setDark] = useState<Typed>(() => typedFrom(base?.surfaces))
  const [logoBackground, setLogoBackground] = useState(base?.surfacesLight?.logoBackground ?? '')
  const [logoBackgroundDark, setLogoBackgroundDark] = useState(base?.surfaces?.logoBackground ?? '')
  const [logoHeight, setLogoHeight] = useState(base === null ? NEW_LOGO_HEIGHT : (base.logoHeight ?? LOGO_HEIGHT.stored))
  const [files, setFiles] = useState<Record<FileKey, FileChoice>>({ logo: NO_CHOICE, logoDark: NO_CHOICE, icon: NO_CHOICE, favicon: NO_CHOICE })
  const initialAssignments: AdminBrandAssignments = { hosts: brand?.hosts ?? [], domains: brand?.domains ?? [], users: brand?.users ?? [] }
  const [assignments, setAssignments] = useState<AdminBrandAssignments>(initialAssignments)
  const [error, setError] = useState<Refusal | null>(null)
  const [busy, setBusy] = useState(false)
  // A new brand made by a Save whose assignments then failed: the next Save changes it rather than making another.
  const [madeId, setMadeId] = useState<string | null>(null)
  const [folds, setFolds] = useState<Record<Fold, boolean>>({
    dark: (base?.accentDark ?? null) !== null || (base?.logoDarkUrl ?? null) !== null || (base?.surfaces?.logoBackground ?? '') !== '',
    icons: false,
    colours: anySet(typedFrom(base?.surfacesLight)) || anySet(typedFrom(base?.surfaces)),
    more: false,
  })
  const [colourMode, setColourMode] = useState<BrandMode>('light')
  const [previewMode, setPreviewMode] = useState<BrandMode>('light')
  const [previewPage, setPreviewPage] = useState<PreviewPage>('webmail')
  const [previewOpen, setPreviewOpen] = useState(false)
  const [leaveTo, setLeaveTo] = useState<string | null>(null)
  const [deleting, setDeleting] = useState(false)

  const design = JSON.stringify({ name, accent, accentDark, language, light, dark, logoBackground, logoBackgroundDark, logoHeight, files: Object.values(files).map((choice) => [choice.file?.name ?? null, choice.file?.size ?? 0, choice.remove]) })
  const [initialDesign] = useState(design)
  const designDirty = design !== initialDesign
  const assignmentsDirty = JSON.stringify(assignments) !== JSON.stringify(initialAssignments)
  // A copy isn't kept until saved, even untouched.
  const dirty = designDirty || assignmentsDirty || (brand === null && copy !== null)
  useLeaveGuard(dirty && !busy, setLeaveTo)

  const picked = {
    logo: useFileUrl(files.logo.file),
    logoDark: useFileUrl(files.logoDark.file),
    icon: useFileUrl(files.icon.file),
    favicon: useFileUrl(files.favicon.file),
  }
  const stored: Record<FileKey, string | null> = {
    logo: base?.logoUrl ?? null,
    logoDark: base?.logoDarkUrl ?? null,
    icon: base?.iconUrl ?? null,
    favicon: base?.faviconUrl ?? null,
  }
  const shown = (key: FileKey) => picked[key] ?? (files[key].remove ? null : stored[key])
  const logoUrl = shown('logo')
  const logoDarkUrl = shown('logoDark')
  const iconUrl = shown('icon')
  const faviconUrl = shown('favicon')

  const lightProblem = colourProblem(light, 'light', t) ?? serverColourProblem(error, 'surfacesLight', light)
  const darkProblem = colourProblem(dark, 'dark', t) ?? serverColourProblem(error, 'surfaces', dark)
  const fieldError = (field: string) => (error?.field === field ? error.text : null)
  const clearError = (field: string) => {
    if (error !== null && (error.field === field || error.field.startsWith(`${field}.`))) setError(null)
  }
  const setFold = (fold: Fold, open: boolean) => setFolds((previous) => ({ ...previous, [fold]: open }))

  const lightPage = paletteFor('light', surfacesFrom(light)).background
  const darkPage = paletteFor('dark', surfacesFrom(dark)).background
  const lightAccentReads = accentReads(accent, lightPage)
  const darkAccentReads = accentDark.trim() === '' ? null : accentReads(accentDark, darkPage)

  /** Opens the fold a field is in and puts the focus there, once it is drawn. */
  function reveal(field: string) {
    if (field === 'accentDark' || field === 'logoDark' || field === 'surfaces.logoBackground') setFold('dark', true)
    if (field === 'icon' || field === 'favicon') setFold('icons', true)
    if (field === 'language') setFold('more', true)
    if ((field.startsWith('surfaces.') || field.startsWith('surfacesLight.')) && !field.endsWith('.logoBackground')) {
      setFold('colours', true)
      setColourMode(field.startsWith('surfaces.') ? 'dark' : 'light')
    }
    const target: Record<string, string> = {
      name: `${id}-name`,
      accent: `${id}-accent`,
      accentDark: `${id}-accent-dark`,
      language: `${id}-language`,
      logoHeight: `${id}-logo-height`,
      logo: `${id}-light-logo-choose`,
      logoDark: `${id}-dark-logo-choose`,
      icon: `${id}-icon-choose`,
      favicon: `${id}-favicon-choose`,
      hosts: `${id}-hosts`,
      domains: `${id}-domains`,
      users: `${id}-users`,
    }
    const colour = /^(surfaces|surfacesLight)\.(\w+)$/.exec(field)
    const at = colour === null ? target[field] : `${id}-${colour[1] === 'surfaces' ? 'dark' : 'light'}-${colour[2]}`
    if (at !== undefined) requestAnimationFrame(() => document.getElementById(at)?.focus())
  }

  function refuse(refusal: Refusal) {
    setError(refusal)
    reveal(refusal.field)
  }

  async function filesToSend(): Promise<AdminBrandFiles> {
    const out: AdminBrandFiles = {}
    for (const key of ['logo', 'logoDark', 'icon', 'favicon'] as const) {
      const choice = files[key]
      if (choice.file !== null) out[key] = choice.file
      else if (brand === null && madeId === null && copy !== null && !choice.remove && stored[key] !== null) out[key] = await storedFile(stored[key], key)
    }
    return out
  }

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const trimmed = name.trim()
    if (trimmed === '' || trimmed.length > 64) return refuse({ field: 'name', text: t('admin.brands.nameNeeded') })
    if (accent.trim() !== '' && !HEX.test(accent.trim())) return refuse({ field: 'accent', text: t('admin.brand.accentInvalid') })
    if (accentDark.trim() !== '' && !HEX.test(accentDark.trim())) return refuse({ field: 'accentDark', text: t('admin.brand.accentInvalid') })
    if (logoBackground.trim() !== '' && !HEX.test(logoBackground.trim())) return refuse({ field: 'surfacesLight.logoBackground', text: t('admin.brand.accentInvalid') })
    if (logoBackgroundDark.trim() !== '' && !HEX.test(logoBackgroundDark.trim())) return refuse({ field: 'surfaces.logoBackground', text: t('admin.brand.accentInvalid') })
    // The colours say what's wrong beside themselves; Save opens them there.
    if (lightProblem !== null) return reveal(`surfacesLight.${lightProblem.key}`)
    if (darkProblem !== null) return reveal(`surfaces.${darkProblem.key}`)

    const startedAt = Date.now()
    setBusy(true)
    setError(null)
    const fields: AdminBrandFields = {
      name: trimmed,
      accent: accent.trim(),
      accentDark: accentDark.trim(),
      radius: base?.radius ?? undefined,
      language: language === NO_LANGUAGE ? '' : language,
      logoHeight,
      surfaces: surfacesFrom(dark, logoBackgroundDark),
      surfacesLight: surfacesFrom(light, logoBackground),
      removeLogo: files.logo.remove && files.logo.file === null,
      removeLogoDark: files.logoDark.remove && files.logoDark.file === null,
      removeIcon: files.icon.remove && files.icon.file === null,
      removeFavicon: files.favicon.remove && files.favicon.file === null,
    }
    let brandId = brand?.id ?? madeId
    try {
      try {
        if (brandId === null) {
          const made = await createBrand(fields, await filesToSend())
          brandId = made.id
          setMadeId(made.id)
        } else if (designDirty || madeId !== null) {
          await updateBrand(brandId, fields, await filesToSend())
        }
      } catch (err) {
        refuse({ field: designRefusal(err), text: adminErrorText(err, 'admin.brand.saveFailed') })
        return
      }
      const anyAssigned = assignments.hosts.length + assignments.domains.length + assignments.users.length > 0
      if (assignmentsDirty || (brand === null && anyAssigned)) {
        try {
          await setBrandAssignments(brandId, assignments)
        } catch (err) {
          refuse({ field: assignmentRefusal(err), text: adminErrorText(err, 'admin.brand.saveFailed') })
          return
        }
      }
      notify({ tone: 'success', text: t('admin.brand.saved'), startedAt })
      onSaved()
      if (brand === null) void navigate(brandPath(brandId), { replace: true })
    } finally {
      setBusy(false)
    }
  }

  function setFile(key: FileKey, choice: FileChoice) {
    setFiles((previous) => ({ ...previous, [key]: choice }))
    if (choice.error === null) clearError(key)
  }

  const fileField = (key: FileKey, at: string, props: { label: string; removeLabel: string; hint: string; emptyHint: string; kind: 'logo' | 'icon' | 'favicon' }, children?: ReactNode) => (
    <BrandFileField
      id={at}
      kind={props.kind}
      label={props.label}
      removeLabel={props.removeLabel}
      hint={props.hint}
      emptyHint={props.emptyHint}
      hasFile={shown(key) !== null}
      fileName={files[key].file?.name ?? null}
      error={files[key].error ?? fieldError(key)}
      onPick={(file) => setFile(key, { file, remove: false, error: null })}
      onError={(problem) => setFiles((previous) => ({ ...previous, [key]: { ...previous[key], error: problem } }))}
      onRemove={() => setFile(key, { file: null, remove: true, error: null })}
    >
      {children}
    </BrandFileField>
  )

  const typed = colourMode === 'light' ? light : dark
  const setTyped = colourMode === 'light' ? setLight : setDark
  const modeProblem = colourMode === 'light' ? lightProblem : darkProblem
  const languageChoices = [
    { value: NO_LANGUAGE, label: t('admin.brand.noLanguage') },
    ...languages.map((item) => ({ value: item.code, label: item.name })),
    // A stored code this build doesn't ship still shows, so saving doesn't drop it unseen.
    ...(language !== NO_LANGUAGE && !languages.some((item) => item.code === language) ? [{ value: language, label: language }] : []),
  ]
  const title = name.trim() || brand?.name || t('admin.brands.new')

  const preview = (where: string) => (
    <BrandPreviewPanel
      id={`${id}-${where}`}
      titled={where === 'wide'}
      page={previewPage}
      onPage={setPreviewPage}
      mode={previewMode}
      onMode={setPreviewMode}
      name={name.trim() || t('admin.brands.new')}
      logoUrl={previewMode === 'dark' ? (logoDarkUrl ?? logoUrl) : logoUrl}
      iconUrl={iconUrl}
      tabIconUrl={faviconUrl ?? iconUrl ?? '/favicon.svg'}
      logoHeight={logoHeight}
      logoBackground={plateColour(previewMode === 'dark' ? logoBackgroundDark.trim() || logoBackground : logoBackground)}
      radius={base?.radius ?? DEFAULT_RADIUS}
      accent={previewMode === 'dark' ? accentDark.trim() || accent : accent}
      surfaces={surfacesFrom(previewMode === 'dark' ? dark : light)}
      problem={previewMode === 'dark' ? darkProblem : lightProblem}
    />
  )

  return (
    <div className="flex w-full max-w-6xl flex-col gap-6">
      <PageHeader title={title}>
        <UnavailableIf reason={offlineReason}>
          <Button type="submit" form={formId} disabled={busy || (brand !== null && !dirty)}>
            {busy ? t('admin.saving') : brand === null ? t('admin.brands.create') : t('admin.save')}
          </Button>
        </UnavailableIf>
        {brand !== null && (
          <RowMenu label={t('admin.actionsFor', { name: brand.name })}>
            <DropdownMenuItem onClick={() => void navigate('/brands/new', { state: { copyOf: brand.id } })}>{t('admin.brands.duplicate')}</DropdownMenuItem>
            <DropdownMenuSeparator />
            <DropdownMenuItem variant="destructive" onClick={() => setDeleting(true)}>
              {t('admin.brands.delete')}
            </DropdownMenuItem>
          </RowMenu>
        )}
      </PageHeader>

      <div className="@container">
        <div className="grid items-start gap-6 @4xl:grid-cols-[minmax(0,1fr)_minmax(18rem,22rem)]">
          <div className="flex min-w-0 flex-col gap-4">
            {/* On a narrow screen the preview waits, folded, above the form. */}
            <div className="@4xl:hidden">
              <FoldCard id={`${id}-preview-fold`} title={t('admin.brand.preview')} open={previewOpen} onOpenChange={setPreviewOpen}>
                {preview('narrow')}
              </FoldCard>
            </div>

            <form id={formId} noValidate className="flex flex-col gap-4" onSubmit={(event) => void handleSubmit(event)}>
              {error?.field === 'form' && <Notice tone="danger">{error.text}</Notice>}

              <BrandCard id={`${id}-identity`} title={t('admin.brands.identity')}>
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
                      clearError('name')
                    }}
                  />
                  {error?.field === 'name' && (
                    <p id={`${id}-name-error`} role="alert" className="text-sm text-destructive">
                      {error.text}
                    </p>
                  )}
                </div>
                {fileField(
                  'logo',
                  `${id}-light`,
                  { kind: 'logo', label: t('admin.brand.logo'), removeLabel: t('admin.brand.removeLogo'), hint: t('admin.brand.logoHint'), emptyHint: t('admin.brand.noLogoHint') },
                  (logoUrl !== null || logoDarkUrl !== null) && (
                    <LogoHeight id={`${id}-logo-height`} value={logoHeight} error={fieldError('logoHeight')} onChange={(value) => {
                      setLogoHeight(value)
                      clearError('logoHeight')
                    }} />
                  ),
                )}
                <div className="max-w-sm">
                  <ColourField
                    id={`${id}-light-logoBackground`}
                    label={t('admin.brand.logoBackground')}
                    pickerLabel={t('admin.brand.logoBackgroundPicker')}
                    resetLabel={t('admin.brand.resetLogoBackground')}
                    value={logoBackground}
                    fallback={lightPage}
                    placeholder={t('admin.brand.noLogoBackground')}
                    error={fieldError('surfacesLight.logoBackground')}
                    onChange={(value) => {
                      setLogoBackground(value)
                      clearError('surfacesLight.logoBackground')
                    }}
                  />
                </div>
                <div className="max-w-sm">
                  <ColourField
                    id={`${id}-accent`}
                    label={t('admin.brand.accent')}
                    pickerLabel={t('admin.brand.accentPicker')}
                    resetLabel={t('admin.brand.resetAccent')}
                    value={accent}
                    fallback={DEFAULT_SURFACES.light.highlight}
                    error={fieldError('accent')}
                    note={lightAccentReads === false ? t('admin.brand.tooFaint') : null}
                    onChange={(value) => {
                      setAccent(value)
                      clearError('accent')
                    }}
                  />
                </div>
              </BrandCard>

              <BrandCard id={`${id}-applies`} title={t('admin.brands.appliesTo')}>
                <Assignments
                  id={id}
                  brand={brand}
                  brands={brands}
                  value={assignments}
                  initial={initialAssignments}
                  disabled={busy}
                  fieldError={fieldError}
                  onChange={(next) => {
                    setAssignments(next)
                    if (error !== null && ['hosts', 'domains', 'users', 'assignments'].includes(error.field)) setError(null)
                  }}
                />
              </BrandCard>

              <FoldCard id={`${id}-dark`} title={t('admin.brands.darkMode')} open={folds.dark} onOpenChange={(open) => setFold('dark', open)}>
                {fileField('logoDark', `${id}-dark`, {
                  kind: 'logo',
                  label: t('admin.brand.logo'),
                  removeLabel: t('admin.brand.removeLogo'),
                  hint: t('admin.brand.logoHint'),
                  emptyHint: t('admin.brand.sameAsLight'),
                })}
                <div className="max-w-sm">
                  <ColourField
                    id={`${id}-dark-logoBackground`}
                    label={t('admin.brand.logoBackground')}
                    pickerLabel={t('admin.brand.logoBackgroundPickerDark')}
                    resetLabel={t('admin.brand.resetLogoBackgroundDark')}
                    value={logoBackgroundDark}
                    fallback={plateColour(logoBackground) ?? darkPage}
                    placeholder={t('admin.brand.sameAsLight')}
                    error={fieldError('surfaces.logoBackground')}
                    onChange={(value) => {
                      setLogoBackgroundDark(value)
                      clearError('surfaces.logoBackground')
                    }}
                  />
                </div>
                <div className="max-w-sm">
                  <ColourField
                    id={`${id}-accent-dark`}
                    label={t('admin.brand.accent')}
                    pickerLabel={t('admin.brand.accentPickerDark')}
                    resetLabel={t('admin.brand.resetAccentDark')}
                    value={accentDark}
                    fallback={HEX.test(accent.trim()) ? accent.trim().toLowerCase() : DEFAULT_SURFACES.dark.highlight}
                    placeholder={t('admin.brand.sameAsLight')}
                    error={fieldError('accentDark')}
                    note={darkAccentReads === false ? t('admin.brand.tooFaint') : null}
                    onChange={(value) => {
                      setAccentDark(value)
                      clearError('accentDark')
                    }}
                  />
                </div>
              </FoldCard>

              <FoldCard id={`${id}-icons`} title={t('admin.brands.icons')} open={folds.icons} onOpenChange={(open) => setFold('icons', open)}>
                {fileField('icon', id, { kind: 'icon', label: t('admin.brand.appIcon'), removeLabel: t('admin.brand.removeIcon'), hint: t('admin.brand.iconRule'), emptyHint: t('admin.brand.noIconHint') })}
                {fileField('favicon', id, {
                  kind: 'favicon',
                  label: t('admin.brand.tabIcon'),
                  removeLabel: t('admin.brand.removeFavicon'),
                  hint: t('admin.brand.faviconRule'),
                  emptyHint: t('admin.brand.fromAppIcon'),
                })}
              </FoldCard>

              <FoldCard id={`${id}-colours`} title={t('admin.brands.customColours')} open={folds.colours} onOpenChange={(open) => setFold('colours', open)}>
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <Segmented
                    label={t('admin.brands.customColours')}
                    value={colourMode}
                    options={[
                      { value: 'light', label: t('admin.brand.light') },
                      { value: 'dark', label: t('admin.brand.dark') },
                    ]}
                    onChange={setColourMode}
                  />
                  {(anySet(light) || anySet(dark)) && (
                    <Button
                      type="button"
                      variant="ghost"
                      size="sm"
                      onClick={() => {
                        setLight(NO_COLOURS)
                        setDark(NO_COLOURS)
                        clearError('surfaces')
                        clearError('surfacesLight')
                      }}
                    >
                      {t('admin.brand.resetColours')}
                    </Button>
                  )}
                </div>
                <div className="grid gap-4 @lg:grid-cols-2">
                  {COLOURS.map(({ key, label }) => {
                    const colour = t(label)
                    return (
                      <ColourField
                        key={`${colourMode}-${key}`}
                        id={`${id}-${colourMode}-${key}`}
                        label={colour}
                        pickerLabel={t(colourMode === 'light' ? 'admin.brand.colourPickerLight' : 'admin.brand.colourPickerDark', { colour })}
                        resetLabel={t('admin.brand.resetColour', { colour })}
                        value={typed[key]}
                        fallback={DEFAULT_SURFACES[colourMode][key]}
                        error={modeProblem?.key === key ? modeProblem.text : null}
                        onChange={(value) => {
                          setTyped((previous) => ({ ...previous, [key]: value }))
                          clearError(colourMode === 'light' ? 'surfacesLight' : 'surfaces')
                        }}
                      />
                    )
                  })}
                </div>
              </FoldCard>

              <FoldCard id={`${id}-more`} title={t('admin.brands.more')} open={folds.more} onOpenChange={(open) => setFold('more', open)}>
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
              </FoldCard>
            </form>
          </div>

          {/* On a wide screen the preview stays in view beside the form. */}
          <aside aria-label={t('admin.brand.preview')} className="sticky top-4 hidden @4xl:block">
            <Card>
              <CardContent>{preview('wide')}</CardContent>
            </Card>
          </aside>
        </div>
      </div>

      <ConfirmDialog
        open={leaveTo !== null}
        title={t('admin.brands.discardTitle')}
        confirm={t('admin.brands.discard')}
        failed="admin.brand.saveFailed"
        onConfirm={async () => {
          const to = leaveTo
          setLeaveTo(null)
          if (to !== null) await navigate(to)
        }}
        onClose={() => setLeaveTo(null)}
      />
      {brand !== null && (
        <ConfirmDialog
          open={deleting}
          title={t('admin.brands.deleteTitle', { name: brand.name })}
          confirm={t('admin.brands.delete')}
          failed="admin.brands.deleteFailed"
          onConfirm={async () => {
            await deleteBrand(brand.id)
            void navigate('/brands', { replace: true })
          }}
          onClose={() => setDeleting(false)}
        />
      )}
    </div>
  )
}

/** The logo's height where the whole logo shows, with the number beside it. */
function LogoHeight({ id, value, error, onChange }: { id: string; value: number; error: string | null; onChange: (value: number) => void }) {
  const t = useT()
  return (
    <div className="mt-2 flex max-w-sm flex-col gap-1.5">
      <div className="flex items-baseline justify-between gap-2">
        <Label htmlFor={id}>{t('admin.brand.logoHeight')}</Label>
        <output htmlFor={id} className="text-sm tabular-nums">
          {t('admin.brand.pixels', { count: value })}
        </output>
      </div>
      <input
        id={id}
        type="range"
        min={LOGO_HEIGHT.min}
        max={LOGO_HEIGHT.max}
        step={1}
        value={value}
        className="w-full accent-primary pointer-coarse:h-11"
        aria-invalid={error !== null || undefined}
        aria-describedby={error !== null ? `${id}-error` : undefined}
        onChange={(event) => onChange(Number(event.target.value))}
      />
      {error !== null && (
        <p id={`${id}-error`} role="alert" className="text-sm text-destructive">
          {error}
        </p>
      )}
    </div>
  )
}

/**
 * The preview: a page (the webmail, sign-in, the browser tab) in Light or Dark, its drawing, and in words what the drawing shows that
 * matters (whether the accent is used there, and any text that won't read), since the drawing is
 * hidden from screen readers.
 */
function BrandPreviewPanel({
  id,
  titled,
  page: shownPage,
  onPage,
  mode,
  onMode,
  name,
  logoUrl,
  iconUrl,
  tabIconUrl,
  logoHeight,
  logoBackground,
  radius,
  accent,
  surfaces,
  problem,
}: {
  id: string
  /** Shows its own heading; folded, the fold's title is the heading. */
  titled: boolean
  page: PreviewPage
  onPage: (page: PreviewPage) => void
  mode: BrandMode
  onMode: (mode: BrandMode) => void
  name: string
  logoUrl: string | null
  iconUrl: string | null
  tabIconUrl: string
  logoHeight: number
  logoBackground: string | null
  radius: string
  /** The accent asked for in this mode, as typed. */
  accent: string
  surfaces: BrandSurfaces
  problem: Problem | null
}) {
  const t = useT()
  const page = paletteFor(mode, surfaces).background
  const reads = accentReads(accent, page)
  const problemLabel = problem === null ? undefined : COLOURS.find((colour) => colour.key === problem.key)?.label
  return (
    <div className="flex flex-col gap-3">
      {titled && (
        <h2 id={`${id}-title`} className="text-sm font-medium">
          {t('admin.brand.preview')}
        </h2>
      )}
      <div className="flex flex-wrap items-center gap-2">
        <Segmented
          label={t('admin.brand.preview')}
          value={shownPage}
          options={[
            { value: 'webmail', label: t('admin.brand.page.webmail') },
            { value: 'signIn', label: t('admin.brand.page.signIn') },
            { value: 'tab', label: t('admin.brand.page.tab') },
          ]}
          onChange={onPage}
        />
        <Segmented
          label={t('admin.brand.mode')}
          value={mode}
          options={[
            { value: 'light', label: t('admin.brand.light') },
            { value: 'dark', label: t('admin.brand.dark') },
          ]}
          onChange={onMode}
        />
      </div>
      <ModePreview
        page={shownPage}
        mode={mode}
        name={name}
        logoUrl={logoUrl}
        iconUrl={iconUrl}
        tabIconUrl={tabIconUrl}
        logoHeight={logoHeight}
        logoBackground={logoBackground}
        radius={radius}
        accent={reads === true ? accent.trim().toLowerCase() : null}
        surfaces={surfaces}
      />
      {(reads !== null || problem !== null) && (
        <ul className="flex flex-col gap-1 text-xs">
          {reads !== null && <li className={reads ? 'text-muted-foreground' : 'text-destructive'}>{reads ? t('admin.brand.accentUsed') : t('admin.brand.accentFaint')}</li>}
          {problem !== null && problemLabel !== undefined && (
            <li className="text-destructive">{t('admin.brand.problemOn', { colour: t(problemLabel), problem: problem.text })}</li>
          )}
        </ul>
      )}
    </div>
  )
}

/**
 * Chips picked in a searchable list, each with its own Remove: web addresses, mail domains, people.
 * With `accepts`, a typed value it takes is offered too, for a name the list doesn't know yet.
 */
function ChipPicker({
  id,
  label,
  values,
  choices,
  accepts,
  error,
  onChange,
  disabled,
}: {
  id: string
  label: string
  values: readonly string[]
  choices: readonly string[]
  accepts?: (typed: string) => boolean
  error: string | null
  onChange: (values: string[]) => void
  disabled?: boolean
}) {
  const t = useT()
  const anchor = useRef<HTMLDivElement>(null)
  const [query, setQuery] = useState('')
  const typed = query.trim().toLowerCase()
  const offered = accepts !== undefined && typed !== '' && accepts(typed) && !choices.includes(typed) && !values.includes(typed) ? [typed] : []
  return (
    <div className="flex flex-col gap-1.5">
      <Label htmlFor={id}>{label}</Label>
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
                  <ComboboxChip key={value} removeLabel={t('admin.patterns.remove', { value })}>
                    <span dir="ltr" className="font-mono">
                      {value}
                    </span>
                  </ComboboxChip>
                ))}
                <ComboboxChipsInput
                  id={id}
                  dir="ltr"
                  autoComplete="off"
                  spellCheck={false}
                  aria-invalid={error !== null || undefined}
                  aria-describedby={error !== null ? `${id}-error` : undefined}
                  placeholder={selected.length === 0 ? t('admin.brands.add') : undefined}
                />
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
      {error !== null && (
        <p id={`${id}-error`} role="alert" className="text-sm text-destructive">
          {error}
        </p>
      )}
    </div>
  )
}

/** What the brand applies to; saving takes each item from any brand that had it. */
function Assignments({
  id,
  brand,
  brands,
  value,
  initial,
  disabled,
  fieldError,
  onChange,
}: {
  id: string
  brand: AdminBrand | null
  brands: readonly AdminBrand[]
  value: AdminBrandAssignments
  initial: AdminBrandAssignments
  disabled: boolean
  fieldError: (field: string) => string | null
  onChange: (value: AdminBrandAssignments) => void
}) {
  const t = useT()
  const domains = useDomains()
  const app = useAppInfo()
  const settings = useAdminLoad(getSettings)
  const loadUsers = useCallback(() => listUsers(), [])
  const users = useAdminLoad(loadUsers)

  // Items another brand has now, which saving moves here.
  const elsewhere = brands
    .filter((other) => other.id !== brand?.id)
    .flatMap((other) =>
      [...other.hosts, ...other.domains, ...other.users]
        .filter((item) => !initial.hosts.includes(item) && !initial.domains.includes(item) && !initial.users.includes(item))
        .filter((item) => value.hosts.includes(item) || value.domains.includes(item) || value.users.includes(item))
        .map((item) => ({ item, from: other.name })),
    )

  // The webmail's own addresses and every address a brand applies to: the hosts this install knows.
  const webmailHosts = [hostOf(app?.webmailUrl), hostOf(settings.data?.webmail.value.url)].filter((host) => host !== null)
  const hostChoices = [...new Set([...webmailHosts, ...brands.flatMap((other) => other.hosts), ...value.hosts])].sort()
  const domainChoices = [...new Set([...(domains.data ?? []).map((item) => item.domain), ...value.domains])].sort()
  const userChoices = [...new Set([...(users.data ?? []).map((item) => item.address.toLowerCase()), ...value.users])].sort()

  return (
    <>
      <ChipPicker
        id={`${id}-hosts`}
        label={t('admin.brands.hosts')}
        values={value.hosts}
        choices={hostChoices}
        accepts={isHostName}
        error={fieldError('hosts')}
        disabled={disabled}
        onChange={(hosts) => onChange({ ...value, hosts })}
      />
      <ChipPicker
        id={`${id}-domains`}
        label={t('admin.brands.domains')}
        values={value.domains}
        choices={domainChoices}
        error={fieldError('domains')}
        disabled={disabled}
        onChange={(next) => onChange({ ...value, domains: next })}
      />
      <ChipPicker
        id={`${id}-users`}
        label={t('admin.brands.users')}
        values={value.users}
        choices={userChoices}
        error={fieldError('users')}
        disabled={disabled || users.data === null}
        onChange={(next) => onChange({ ...value, users: next })}
      />
      {users.error !== null && <p className="text-xs text-destructive">{adminErrorText(users.error, 'admin.users.loadFailed')}</p>}
      <p className="text-xs text-muted-foreground">{t('admin.brands.precedence')}</p>
      {elsewhere.length > 0 && (
        <ul className="flex flex-col gap-1 text-sm">
          {elsewhere.map((entry) => (
            <li key={entry.item} className="flex flex-wrap gap-x-2">
              <span dir="ltr" className="font-mono text-xs">
                {entry.item}
              </span>
              <span className="text-muted-foreground">{t('admin.brands.nowUses', { brand: entry.from })}</span>
            </li>
          ))}
        </ul>
      )}
      {fieldError('assignments') !== null && <Notice tone="danger">{fieldError('assignments')}</Notice>}
    </>
  )
}
