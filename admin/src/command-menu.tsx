/**
 * The command menu, on Ctrl+K (⌘K on a Mac) or the search button in the top bar: go to any page, any
 * page of Settings, any domain or one of its pages, or any mailbox by its address. Mailboxes are fetched when the menu first opens, one request
 * per domain, and kept until the page reloads.
 */
import { useEffect, useMemo, useState } from 'react'
import { useNavigate } from 'react-router'
import { GlobeIcon, InboxIcon, SearchIcon } from 'lucide-react'
import { listMailboxes } from '@eigenpost/api'
import { Button } from '@eigenpost/ui/components/button'
import {
  Command,
  CommandCollection,
  CommandDialog,
  CommandEmpty,
  CommandGroup,
  CommandGroupLabel,
  CommandInput,
  CommandItem,
  CommandList,
  CommandShortcut,
} from '@eigenpost/ui/components/command'
import type { LucideIcon } from 'lucide-react'
import { DOMAIN_PAGES, SECTION_GROUPS } from '@/section-list'
import { DOMAIN_HOME, domainPath, useDomains } from '@/domains-state'
import { useT } from '@/i18n'
import { useBundled } from '@/app-info-state'

interface Entry {
  id: string
  label: string
  to: string
  icon: LucideIcon
  /** Why it can't be opened here. */
  unavailable?: string
}

interface Group {
  value: string
  label: string
  items: Entry[]
}

const IS_MAC = typeof navigator !== 'undefined' && /mac|iphone|ipad/i.test(navigator.platform || navigator.userAgent)

/** Every mailbox address of every domain, once the menu has been opened. */
function useAllMailboxes(wanted: boolean, domains: string[]): Entry[] {
  const [entries, setEntries] = useState<Entry[]>([])
  const key = domains.join(',')
  useEffect(() => {
    if (!wanted || key === '') return
    let current = true
    const list = key.split(',')
    Promise.allSettled(list.map((domain) => listMailboxes(domain).then((found) => ({ domain, found })))).then((results) => {
      if (!current) return
      const next: Entry[] = []
      for (const result of results) {
        if (result.status === 'rejected') {
          console.warn('Loading mailboxes for the command menu failed', result.reason)
          continue
        }
        for (const mailbox of result.value.found) {
          next.push({
            id: `mailbox:${mailbox.address}`,
            label: mailbox.address,
            to: `${domainPath(result.value.domain, 'mailboxes')}?mailbox=${encodeURIComponent(mailbox.address)}`,
            icon: InboxIcon,
          })
        }
      }
      setEntries(next)
    })
    return () => {
      current = false
    }
  }, [wanted, key])
  return entries
}

export function CommandMenu() {
  const t = useT()
  const navigate = useNavigate()
  const [open, setOpen] = useState(false)
  const [opened, setOpened] = useState(false)
  const { data } = useDomains()
  const bundled = useBundled()
  // Without a mail server of its own there are no domain or mailbox pages to go to.
  const domains = useMemo(() => (bundled === false ? [] : (data ?? []).map((item) => item.domain)), [data, bundled])
  const mailboxes = useAllMailboxes(opened, domains)

  useEffect(() => {
    function onKeyDown(event: KeyboardEvent) {
      if (event.key.toLowerCase() === 'k' && (event.metaKey || event.ctrlKey) && !event.altKey && !event.shiftKey) {
        event.preventDefault()
        setOpened(true)
        setOpen((value) => !value)
      }
    }
    window.addEventListener('keydown', onKeyDown)
    return () => window.removeEventListener('keydown', onKeyDown)
  }, [])

  const groups: Group[] = [
    {
      value: 'pages',
      label: t('admin.command.pages'),
      items: SECTION_GROUPS.flatMap((group) =>
        group.sections.map((section) => ({
          id: `page:${section.path}`,
          // A page of Settings is named with it: "Settings: Mail", not "Mail" twice.
          label: group.label === 'admin.section.settings' ? t('admin.command.settingsGroup', { group: t(section.label) }) : t(section.label),
          to: `/${section.path}`,
          icon: section.icon,
          unavailable: section.bundledOnly && bundled === false ? t('admin.bundledOnly') : undefined,
        })),
      ),
    },
    {
      value: 'domains',
      label: t('admin.section.domains'),
      items: domains.flatMap((domain) => [
        { id: `domain:${domain}`, label: domain, to: domainPath(domain, DOMAIN_HOME), icon: GlobeIcon },
        ...DOMAIN_PAGES.map((page) => ({
          id: `domain:${domain}:${page.path}`,
          label: t('admin.command.domainPage', { domain, page: t(page.label) }),
          to: domainPath(domain, page.path),
          icon: page.icon,
        })),
      ]),
    },
    { value: 'mailboxes', label: t('admin.section.mailboxes'), items: mailboxes },
  ].filter((group) => group.items.length > 0)

  function go(entry: Entry) {
    setOpen(false)
    void navigate(entry.to)
  }

  return (
    <>
      <Button
        type="button"
        variant="outline"
        size="sm"
        aria-label={t('admin.command.open')}
        aria-keyshortcuts={IS_MAC ? 'Meta+K' : 'Control+K'}
        className="gap-2 text-muted-foreground max-sm:size-7 max-sm:border-transparent max-sm:p-0 max-sm:pointer-coarse:size-11 sm:w-48 sm:justify-start"
        onClick={() => {
          setOpened(true)
          setOpen(true)
        }}
      >
        <SearchIcon data-icon="inline-start" />
        <span className="max-sm:hidden">{t('admin.command.search')}</span>
        <CommandShortcut className="ms-auto max-sm:hidden">{IS_MAC ? '⌘K' : 'Ctrl K'}</CommandShortcut>
      </Button>
      <CommandDialog open={open} onOpenChange={setOpen} label={t('admin.command.label')}>
        <Command open inline autoHighlight="always" keepHighlight items={groups} itemToStringValue={(item: Entry) => item.label}>
          <CommandInput aria-label={t('admin.command.search')} placeholder={t('admin.command.search')} />
          <CommandEmpty>{t('admin.command.noMatch')}</CommandEmpty>
          <CommandList>
            {(group: Group) => (
              <CommandGroup key={group.value} items={group.items}>
                <CommandGroupLabel>{group.label}</CommandGroupLabel>
                <CommandCollection>
                  {(entry: Entry) => (
                    <CommandItem key={entry.id} value={entry} disabled={entry.unavailable !== undefined} onClick={() => go(entry)}>
                      <entry.icon aria-hidden="true" />
                      <span className="min-w-0 truncate">{entry.label}</span>
                      {entry.unavailable !== undefined && (
                        <span className="ms-auto shrink-0 text-xs text-muted-foreground">{entry.unavailable}</span>
                      )}
                    </CommandItem>
                  )}
                </CommandCollection>
              </CommandGroup>
            )}
          </CommandList>
        </Command>
      </CommandDialog>
    </>
  )
}
