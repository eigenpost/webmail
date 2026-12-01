/**
 * The admin app's Brands pages. Brands lists the named designs and what each is given to: web
 * addresses, mail domains and people. A brand opens on its own page (`/brands/:id`, `/brands/new` for a
 * new one): its name, logo and accent with a small sign-in card in that brand, then what it is given
 * to. Giving something to a brand takes it from any other. The operator file's brands show read-only.
 */
import { useCallback, useEffect, useId, useState, type FormEvent } from 'react'
import { Link, useNavigate, useParams } from 'react-router'
import { PlusIcon, XIcon } from 'lucide-react'
import { createBrand, deleteBrand, listBrands, listUsers, setBrandAssignments, updateBrand } from '@imapio/api'
import type { AdminBrand, AdminBrandAssignments } from '@imapio/api/types'
import { Button } from '@imapio/ui/components/button'
import { Input } from '@imapio/ui/components/input'
import { Label } from '@imapio/ui/components/label'
import { Notice } from '@imapio/ui/components/notice'
import { UnavailableIf } from '@imapio/ui/components/unavailable'
import { useNotify } from '@imapio/ui/lib/notify'
import { AccentField, BrandPreview, LogoField } from '@/brand-fields'
import { HEX, accentStyle } from '@/brand-colors'
import {
  AdminListSkeleton,
  AdminLoadError,
  ConfirmDialog,
  EmptyLine,
  Facts,
  Page,
  PageHeader,
  SearchableSelect,
  SectionHeading,
  StatusBadge,
} from '@/sections/admin-shared'
import { DataCell, DataRow, DataTable } from '@/data-table'
import { PatternList } from '@/pattern-list'
import { isHostName } from '@/patterns'
import { adminErrorText, useAdminLoad } from '@/use-admin'
import { useDomains } from '@/domains-state'
import { useOfflineReason } from '@/offline'
import { useTrailName } from '@/trail'
import { useT } from '@/i18n'

function brandPath(id: string): string {
  return `/brands/${encodeURIComponent(id)}`
}

const COLUMNS = '@3xl:grid-cols-[minmax(0,1.2fr)_minmax(0,2fr)_10rem]'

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
        <DataTable label={t('admin.section.brands')} columns={COLUMNS} heads={[t('admin.brand.name'), t('admin.brands.givenTo'), t('admin.brands.source')]}>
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
              <DataCell label={t('admin.brands.givenTo')}>
                <GivenTo brand={brand} />
              </DataCell>
              <DataCell label={t('admin.brands.source')}>
                <StatusBadge tone="neutral">{brand.source === 'file' ? t('admin.source.file') : t('admin.source.dashboard')}</StatusBadge>
              </DataCell>
            </DataRow>
          ))}
        </DataTable>
      )}
    </Page>
  )
}

/** What a brand is given to, in one line: "mail.example.com, example.org, 2 people". */
function GivenTo({ brand }: { brand: AdminBrand }) {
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
      <PageHeader title={isNew ? t('admin.brands.new') : (brand?.name ?? t('admin.section.brands'))}>
        {brand !== null && brand.source === 'file' && <StatusBadge tone="neutral">{t('admin.source.file')}</StatusBadge>}
      </PageHeader>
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
      {brand !== null && brand.source === 'file' && <FileBrand brand={brand} />}
      {brand !== null && brand.source === 'dashboard' && (
        <>
          <DesignForm key={`${brand.id}-${JSON.stringify([brand.name, brand.accent, brand.logoUrl])}`} brand={brand} onSaved={reload} />
          <Assignments key={`${brand.id}-${JSON.stringify([brand.hosts, brand.domains, brand.users])}`} brand={brand} brands={data ?? []} onSaved={reload} />
          <DeleteBrand brand={brand} />
        </>
      )}
    </Page>
  )
}

/** The operator file's brand: what it looks like and what it is given to, unchangeable here. */
function FileBrand({ brand }: { brand: AdminBrand }) {
  const t = useT()
  const none = <span className="text-muted-foreground">{t('admin.brands.givenToNone')}</span>
  return (
    <>
      <section aria-labelledby="brand-design" className="flex flex-col gap-4">
        <SectionHeading id="brand-design" title={t('admin.brands.design')} />
        <div className="flex flex-col gap-8 @2xl:flex-row @2xl:items-start">
          <Facts
            className="w-full max-w-sm"
            items={[
              { label: t('admin.brand.name'), value: brand.name },
              { label: t('admin.brand.accent'), value: brand.accent ?? '–' },
            ]}
          />
          <BrandPreview name={brand.name} logoUrl={brand.logoUrl} style={accentStyle(brand.accent ?? '')} />
        </div>
      </section>
      <section aria-labelledby="brand-given" className="flex flex-col gap-4">
        <SectionHeading id="brand-given" title={t('admin.brands.givenTo')} />
        <Facts
          items={[
            { label: t('admin.brands.hosts'), value: brand.hosts.length > 0 ? brand.hosts.join(', ') : none },
            { label: t('admin.brands.domains'), value: brand.domains.length > 0 ? brand.domains.join(', ') : none },
          ]}
        />
      </section>
    </>
  )
}

/** The name, logo and accent; a new brand is made on Save and opens on its own page. */
function DesignForm({ brand, onSaved }: { brand: AdminBrand | null; onSaved: () => void }) {
  const t = useT()
  const id = useId()
  const notify = useNotify()
  const navigate = useNavigate()
  const offlineReason = useOfflineReason()
  const [name, setName] = useState(brand?.name ?? '')
  const [accent, setAccent] = useState(brand?.accent ?? '')
  const [logo, setLogo] = useState<File | null>(null)
  const [removeLogo, setRemoveLogo] = useState(false)
  const [logoError, setLogoError] = useState<string | null>(null)
  const [error, setError] = useState<{ field: 'name' | 'accent' | 'form'; text: string } | null>(null)
  const [busy, setBusy] = useState(false)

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

  const storedLogo = brand?.logoUrl ?? null
  const shownLogo = logoPreview ?? (removeLogo ? null : storedLogo)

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
    const startedAt = Date.now()
    setBusy(true)
    setError(null)
    const fields = { name: trimmed, accent: accent.trim(), radius: brand?.radius ?? undefined, removeLogo: removeLogo && logo === null }
    try {
      if (brand === null) {
        const made = await createBrand(fields, logo ?? undefined)
        notify({ tone: 'success', text: t('admin.brand.saved'), startedAt })
        onSaved()
        void navigate(brandPath(made.id), { replace: true })
      } else {
        await updateBrand(brand.id, fields, logo ?? undefined)
        notify({ tone: 'success', text: t('admin.brand.saved'), startedAt })
        onSaved()
      }
    } catch (err) {
      setError({ field: 'form', text: adminErrorText(err, 'admin.brand.saveFailed') })
    } finally {
      setBusy(false)
    }
  }

  return (
    <section aria-labelledby="brand-design" className="flex flex-col gap-4">
      <SectionHeading id="brand-design" title={t('admin.brands.design')} />
      <div className="flex flex-col gap-8 @2xl:flex-row @2xl:items-start">
        <form noValidate className="flex w-full max-w-sm flex-col gap-5" onSubmit={(event) => void handleSubmit(event)}>
          {error?.field === 'form' && <Notice tone="danger">{error.text}</Notice>}
          <div className="flex flex-col gap-1.5">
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
          <LogoField
            id={id}
            hasLogo={shownLogo !== null}
            fileName={logo?.name ?? null}
            error={logoError}
            onError={setLogoError}
            onPick={(file) => {
              setLogo(file)
              setRemoveLogo(false)
            }}
            onRemove={() => {
              setLogo(null)
              setRemoveLogo(storedLogo !== null)
            }}
          />
          <AccentField
            id={id}
            value={accent}
            required={false}
            error={error?.field === 'accent' ? error.text : null}
            onChange={(value) => {
              setAccent(value)
              if (error?.field === 'accent') setError(null)
            }}
          />
          <div>
            <UnavailableIf reason={offlineReason}>
              <Button type="submit" disabled={busy}>
                {busy ? t('admin.saving') : brand === null ? t('admin.brands.create') : t('admin.save')}
              </Button>
            </UnavailableIf>
          </div>
        </form>
        <BrandPreview name={name.trim() || t('admin.section.brands')} logoUrl={shownLogo} style={accentStyle(accent)} />
      </div>
    </section>
  )
}

/** Chips picked from a list (mail domains, people), each with its own Remove. */
function PickList({
  label,
  values,
  choices,
  onChange,
  disabled,
}: {
  label: string
  values: readonly string[]
  choices: readonly string[]
  onChange: (values: string[]) => void
  disabled?: boolean
}) {
  const t = useT()
  const id = useId()
  const left = choices.filter((choice) => !values.includes(choice))
  return (
    <div className="flex flex-col gap-1.5">
      <Label htmlFor={`${id}-pick`}>{label}</Label>
      {values.length === 0 ? (
        <p className="text-sm text-muted-foreground">{t('admin.brands.givenToNone')}</p>
      ) : (
        <ul aria-label={label} className="flex flex-wrap gap-1.5">
          {values.map((value) => (
            <li key={value} className="flex max-w-full min-w-0 items-center gap-0.5 rounded-md bg-muted py-0.5 ps-2 pe-0.5 text-sm">
              <span dir="ltr" className="min-w-0 truncate font-mono text-xs" title={value}>
                {value}
              </span>
              <Button
                type="button"
                variant="ghost"
                size="icon-xs"
                className="shrink-0 text-muted-foreground hover:text-foreground pointer-coarse:size-11"
                disabled={disabled}
                aria-label={t('admin.patterns.remove', { value })}
                onClick={() => onChange(values.filter((item) => item !== value))}
              >
                <XIcon />
              </Button>
            </li>
          ))}
        </ul>
      )}
      <div className="max-w-sm">
        <SearchableSelect
          id={`${id}-pick`}
          choices={left.map((choice) => ({ value: choice, label: choice }))}
          value={null}
          disabled={disabled || left.length === 0}
          placeholder={t('admin.brands.add')}
          searchLabel={t('admin.brands.search')}
          noMatch={t('admin.noMatch')}
          onChange={(value) => onChange([...values, value])}
        />
      </div>
    </div>
  )
}

/** What the brand is given to; saving takes each item from any brand that had it. */
function Assignments({ brand, brands, onSaved }: { brand: AdminBrand; brands: readonly AdminBrand[]; onSaved: () => void }) {
  const t = useT()
  const notify = useNotify()
  const offlineReason = useOfflineReason()
  const domains = useDomains()
  const loadUsers = useCallback(() => listUsers(), [])
  const users = useAdminLoad(loadUsers)
  const initial: AdminBrandAssignments = { hosts: brand.hosts, domains: brand.domains, users: brand.users }
  const [value, setValue] = useState<AdminBrandAssignments>(initial)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const dirty = JSON.stringify(value) !== JSON.stringify(initial)

  // Items another dashboard brand has now, which saving moves here.
  const elsewhere = brands
    .filter((other) => other.id !== brand.id && other.source === 'dashboard')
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

  const domainChoices = [...new Set([...(domains.data ?? []).map((item) => item.domain), ...value.domains])].sort()
  const userChoices = [...new Set([...(users.data ?? []).map((item) => item.address.toLowerCase()), ...value.users])].sort()

  return (
    <section aria-labelledby="brand-given" className="flex flex-col gap-4">
      <SectionHeading id="brand-given" title={t('admin.brands.givenTo')} />
      <PatternList
        label={t('admin.brands.hosts')}
        values={value.hosts}
        valid={isHostName}
        invalidText={t('admin.patterns.invalid')}
        emptyText={t('admin.brands.givenToNone')}
        disabled={busy}
        onChange={(hosts) => setValue({ ...value, hosts })}
      />
      <PickList label={t('admin.brands.domains')} values={value.domains} choices={domainChoices} disabled={busy} onChange={(next) => setValue({ ...value, domains: next })} />
      <PickList label={t('admin.brands.users')} values={value.users} choices={userChoices} disabled={busy || users.data === null} onChange={(next) => setValue({ ...value, users: next })} />
      {users.error !== null && <p className="text-xs text-destructive">{adminErrorText(users.error, 'admin.users.loadFailed')}</p>}
      {elsewhere.length > 0 && (
        <Facts items={elsewhere.map((entry) => ({ label: entry.item, value: t('admin.brands.movesFrom', { brand: entry.from }) }))} />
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
