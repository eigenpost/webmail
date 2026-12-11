/**
 * The list beside every page of Settings (on a phone, the first screen): "Find a setting", the
 * pages, then each account and Add account. Typing replaces the list with what matches, by a
 * setting's name, its page, what its choices are called, and an account's address.
 */
import { useEffect, useId, useMemo, useRef, useState, type KeyboardEvent, type ReactNode } from 'react'
import { Link, useNavigate } from 'react-router'
import {
  BellIcon,
  BookOpenIcon,
  BotIcon,
  CalendarDaysIcon,
  ChevronRightIcon,
  ContactIcon,
  MailIcon,
  PenLineIcon,
  PlusIcon,
  SearchIcon,
  ShieldCheckIcon,
  SlidersHorizontalIcon,
  TriangleAlertIcon,
  type LucideIcon,
} from 'lucide-react'
import { InputGroup, InputGroupAddon, InputGroupInput } from '@eigenpost/ui/components/input-group'
import { Skeleton } from '@eigenpost/ui/components/skeleton'
import { Button } from '@eigenpost/ui/components/button'
import { cn } from '@eigenpost/ui/lib/utils'
import { brand } from '@eigenpost/session/brand'
import { lowerText } from '@eigenpost/i18n/locale-text'
import type { AccountListItem } from '@eigenpost/api/types'
import { accountAddress } from '@/lib/account-address'
import {
  ACCOUNT_PAGE_LABEL,
  ACCOUNT_PAGE_WORDS,
  ACCOUNT_PAGES,
  ACCOUNT_ROWS,
  accountPath,
  PAGE_LABEL,
  rowAnchor,
  SETTINGS,
  settingPath,
  type SettingId,
  type SettingsPageId,
} from '@/lib/settings-index'
import { useT, type Translate } from '@/i18n'

const APPLE = typeof navigator !== 'undefined' && /Mac|iPhone|iPad/.test(navigator.platform)

const PAGE_ICON: Record<SettingsPageId, LucideIcon> = {
  general: SlidersHorizontalIcon,
  reading: BookOpenIcon,
  writing: PenLineIcon,
  notifications: BellIcon,
  calendar: CalendarDaysIcon,
  contacts: ContactIcon,
  security: ShieldCheckIcon,
  assistants: BotIcon,
}

interface Found {
  key: string
  to: string
  label: string
  /** Where it is: its page, or its account. */
  where: string
  /** Everything it is found by, lowercased. */
  text: string
}

/** Lowercased, accents dropped, so "theme" finds "Thème" too. */
function folded(text: string): string {
  return lowerText(text).normalize('NFD').replace(/\p{M}/gu, '')
}

function everything(t: Translate, pages: readonly SettingsPageId[], accounts: AccountListItem[]): Found[] {
  const found: Found[] = []
  const add = (key: string, to: string, label: string, where: string, words: string[] = []) =>
    found.push({ key, to, label, where, text: folded([label, where, ...words].join(' ')) })

  for (const page of pages) add(`page-${page}`, `/settings/${page}`, t(PAGE_LABEL[page]), t('settings.view.title'))
  for (const [id, entry] of Object.entries(SETTINGS) as Array<[SettingId, (typeof SETTINGS)[SettingId]]>) {
    if (!pages.includes(entry.page)) continue
    const words = 'words' in entry ? entry.words.map((word) => t(word)) : []
    add(`setting-${id}`, settingPath(id), t(entry.label, { brand: brand.name }), t(PAGE_LABEL[entry.page]), words)
  }
  for (const account of accounts) {
    const address = accountAddress(account)
    const accounts = t('settings.section.accounts')
    add(`account-${account.id}`, accountPath(account.id), address, accounts)
    for (const page of ACCOUNT_PAGES) {
      const other = ACCOUNT_PAGE_WORDS[page]
      add(`account-${account.id}-${page}`, accountPath(account.id, page), t(ACCOUNT_PAGE_LABEL[page]), address, [accounts, ...(other ? [t(other)] : [])])
    }
    for (const [row, label] of Object.entries(ACCOUNT_ROWS)) {
      // The account's Password row only leads to Security and devices, which has its own result.
      if (row === 'changePassword') continue
      const other = row === 'connection' ? [t('settings.search.words.connection')] : []
      add(`account-${account.id}-${row}`, `${accountPath(account.id)}#${rowAnchor(row)}`, t(label), address, [accounts, ...other])
    }
  }
  return found
}

function matches(all: Found[], query: string): Found[] {
  const words = folded(query).split(/\s+/).filter(Boolean)
  if (words.length === 0) return []
  const hits = all.filter((entry) => words.every((word) => entry.text.includes(word)))
  // Names that start with what was typed first, then names that hold it, then the rest.
  const rank = (entry: Found) => {
    const label = folded(entry.label)
    return label.startsWith(words[0]) ? 0 : label.includes(words[0]) ? 1 : 2
  }
  return hits.map((entry, index) => ({ entry, index })).sort((a, b) => rank(a.entry) - rank(b.entry) || a.index - b.index).map(({ entry }) => entry)
}

export interface SettingsNavProps {
  pages: readonly SettingsPageId[]
  /** The page or account open now; none on a phone's list. */
  current?: { page: SettingsPageId } | { accountId: string }
  accounts: AccountListItem[] | null
  accountsError: Error | null
  onRetryAccounts: () => void
  onAddAccount: () => void
  /** A phone's list: taller rows, a chevron on each. */
  phone?: boolean
}

export function SettingsNav({ pages, current, accounts, accountsError, onRetryAccounts, onAddAccount, phone = false }: SettingsNavProps) {
  const t = useT()
  const navigate = useNavigate()
  const id = useId()
  const [query, setQuery] = useState('')
  const listRef = useRef<HTMLUListElement>(null)
  const searchRef = useRef<HTMLInputElement>(null)

  // Ctrl+K (⌘K on Apple) goes to the search from anywhere on the screen, as in most apps with one.
  // A key something focused already used (a link in the editor) is left to it.
  useEffect(() => {
    const onKey = (event: globalThis.KeyboardEvent) => {
      if (event.defaultPrevented || event.altKey || event.shiftKey) return
      if (!(APPLE ? event.metaKey : event.ctrlKey) || event.key.toLowerCase() !== 'k') return
      event.preventDefault()
      searchRef.current?.focus()
      searchRef.current?.select()
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [])
  const all = useMemo(() => everything(t, pages, accounts ?? []), [t, pages, accounts])
  const results = query.trim() === '' ? null : matches(all, query)

  function open(to: string) {
    setQuery('')
    void navigate(to)
  }

  function moveFocus(event: KeyboardEvent, from: number) {
    const links = listRef.current?.querySelectorAll<HTMLAnchorElement>('a')
    if (!links || links.length === 0) return
    const next = event.key === 'ArrowDown' ? from + 1 : from - 1
    event.preventDefault()
    if (next < 0) document.getElementById(`${id}-search`)?.focus()
    else links[Math.min(next, links.length - 1)].focus()
  }

  const row = phone
    ? 'flex min-h-12 w-full items-center gap-3 px-4 text-start text-base transition-[background-color,box-shadow] duration-(--motion-fast) ease-motion hover:bg-muted active:bg-muted'
    : 'flex min-h-9 w-full items-center gap-2.5 rounded-lg px-2.5 py-1.5 text-start text-sm transition-[background-color,box-shadow] duration-(--motion-fast) ease-motion hover:bg-muted'
  const selected =
    'rounded-s-none bg-selection font-medium text-foreground shadow-[inset_3px_0_0_var(--selection-bar)] rtl:shadow-[inset_-3px_0_0_var(--selection-bar)]'
  const chevron = phone && <ChevronRightIcon aria-hidden="true" className="size-4 shrink-0 text-muted-foreground rtl:-scale-x-100" />

  return (
    <nav aria-label={t('settings.view.sections')} className={cn('group/settings-nav flex flex-col', phone ? 'gap-2 pb-4' : 'gap-4 p-3')}>
      <div className={cn(phone && 'px-4 pt-3')}>
        <InputGroup className={cn(phone && 'h-11')}>
          <InputGroupAddon>
            <SearchIcon />
          </InputGroupAddon>
          <InputGroupInput
            ref={searchRef}
            id={`${id}-search`}
            aria-keyshortcuts={APPLE ? 'Meta+K' : 'Control+K'}
            type="search"
            autoComplete="off"
            aria-label={t('settings.search.label')}
            placeholder={t('settings.search.label')}
            aria-controls={results === null ? undefined : `${id}-results`}
            value={query}
            onChange={(event) => setQuery(event.target.value)}
            onKeyDown={(event) => {
              if (event.key === 'Escape' && query !== '') {
                event.preventDefault()
                setQuery('')
              } else if (event.key === 'Enter' && results !== null && results.length > 0) {
                event.preventDefault()
                open(results[0].to)
              } else if (event.key === 'ArrowDown' && results !== null) {
                moveFocus(event, -1)
              }
            }}
          />
          {query === '' && (
            <InputGroupAddon align="inline-end" aria-hidden="true" className="pointer-coarse:hidden">
              <kbd className="inline-flex h-5 items-center rounded border bg-muted px-1 font-sans text-xs text-muted-foreground">
                {APPLE ? '⌘K' : 'Ctrl K'}
              </kbd>
            </InputGroupAddon>
          )}
        </InputGroup>
      </div>

      <p role="status" className="sr-only">
        {results === null ? '' : results.length === 0 ? t('settings.search.none') : t('settings.search.count', { count: results.length })}
      </p>

      {results !== null && (
        <>
          {results.length === 0 && <p className={cn('text-sm text-muted-foreground', phone ? 'px-4 py-2' : 'px-2.5')}>{t('settings.search.none')}</p>}
          <ul ref={listRef} id={`${id}-results`} className="flex animate-in flex-col gap-0.5 fade-in-0 duration-(--motion-fast) ease-motion">
            {results.map((result, index) => (
              <li key={result.key}>
                <Link
                  to={result.to}
                  onClick={() => setQuery('')}
                  onKeyDown={(event) => {
                    if (event.key === 'ArrowDown' || event.key === 'ArrowUp') moveFocus(event, index)
                    if (event.key === 'Escape') {
                      setQuery('')
                      document.getElementById(`${id}-search`)?.focus()
                    }
                  }}
                  // While the field has focus, the first result is marked: it is the one Enter opens.
                  className={cn(row, 'py-1.5', index === 0 && 'group-has-[input:focus]/settings-nav:bg-muted')}
                >
                  <span className="flex min-w-0 flex-1 flex-col">
                    <span className="wrap-anywhere">{result.label}</span>
                    <span className="truncate text-xs text-muted-foreground">{result.where}</span>
                  </span>
                  {chevron}
                </Link>
              </li>
            ))}
          </ul>
        </>
      )}

      {results === null && (
        <>
          <NavList phone={phone}>
            {pages.map((page) => {
              const Icon = PAGE_ICON[page]
              const here = current !== undefined && 'page' in current && current.page === page
              return (
                <li key={page}>
                  <Link to={`/settings/${page}`} aria-current={here ? 'page' : undefined} className={cn(row, here && selected)}>
                    <Icon aria-hidden="true" className="size-4 shrink-0 text-muted-foreground" />
                    <span className="min-w-0 flex-1 truncate">{t(PAGE_LABEL[page])}</span>
                    {chevron}
                  </Link>
                </li>
              )
            })}
          </NavList>

          <NavList phone={phone} title={t('settings.section.accounts')}>
            {accounts === null && accountsError === null && (
              <li className={cn(phone ? 'px-4' : 'px-2.5')} role="status">
                <span className="sr-only">{t('settings.accounts.loading')}</span>
                <Skeleton className="h-8 w-full rounded-lg" />
              </li>
            )}
            {accounts === null && accountsError !== null && (
              <li className={cn('flex flex-wrap items-center gap-2 text-sm text-destructive', phone ? 'px-4' : 'px-2.5')} role="alert">
                <span>{accountsError.message || t('settings.notifications.accountsLoadFailed')}</span>
                <Button type="button" variant="outline" size="xs" onClick={onRetryAccounts}>
                  {t('settings.shared.retry')}
                </Button>
              </li>
            )}
            {accounts?.map((account) => {
              const address = accountAddress(account)
              const here = current !== undefined && 'accountId' in current && current.accountId === account.id
              const needsUpdate = account.credentialStatus === 'needs_update'
              return (
                <li key={account.id}>
                  <Link
                    to={accountPath(account.id)}
                    aria-current={here ? 'page' : undefined}
                    title={address}
                    className={cn(row, here && selected)}
                  >
                    {needsUpdate ? (
                      <TriangleAlertIcon aria-hidden="true" className="size-4 shrink-0 text-amber-700 dark:text-amber-400" />
                    ) : (
                      <MailIcon aria-hidden="true" className="size-4 shrink-0 text-muted-foreground" />
                    )}
                    <span className="min-w-0 flex-1 truncate">{address}</span>
                    {needsUpdate && (
                      <>
                        <span className="sr-only">,</span> <span className="sr-only">{t('settings.accounts.badge.needsUpdate')}</span>
                      </>
                    )}
                    {chevron}
                  </Link>
                </li>
              )
            })}
            <li>
              <button type="button" onClick={onAddAccount} className={cn(row, 'text-muted-foreground hover:text-foreground')}>
                <PlusIcon aria-hidden="true" className="size-4 shrink-0" />
                <span className="min-w-0 flex-1 truncate">{t('settings.accounts.add')}</span>
              </button>
            </li>
          </NavList>
        </>
      )}
    </nav>
  )
}

function NavList({ title, phone, children }: { title?: string; phone: boolean; children: ReactNode }) {
  const id = useId()
  return (
    <section aria-labelledby={title === undefined ? undefined : id} className="flex flex-col gap-1">
      {title !== undefined && (
        <h2 id={id} className={cn('text-xs font-medium text-muted-foreground', phone ? 'px-4 pt-3' : 'px-2.5 pt-1')}>
          {title}
        </h2>
      )}
      <ul className={cn('flex flex-col', !phone && 'gap-0.5')}>{children}</ul>
    </section>
  )
}
