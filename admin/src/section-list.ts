/** The admin app's pages, grouped as the sidebar shows them. Overview is the first page, at `/`. */
import type { ComponentType } from 'react'
import {
  ActivityIcon,
  AtSignIcon,
  GlobeIcon,
  ImportIcon,
  InboxIcon,
  KeyRoundIcon,
  LayoutDashboardIcon,
  LogInIcon,
  MailCheckIcon,
  PaletteIcon,
  SendHorizontalIcon,
  SlidersHorizontalIcon,
  UsersIcon,
  type LucideIcon,
} from 'lucide-react'
import type { TranslationKey } from '@/i18n'
import { ActivitySection } from '@/sections/activity-section'
import { AddressesSection } from '@/sections/addresses-section'
import { BrandSection } from '@/sections/brand-section'
import { DeliverabilitySection } from '@/sections/deliverability-section'
import { DomainsSection } from '@/sections/domains-section'
import { ImportSection } from '@/sections/import-section'
import { MailboxesSection } from '@/sections/mailboxes-section'
import { OutgoingSection } from '@/sections/outgoing-section'
import { OverviewSection } from '@/sections/overview-section'
import { UsersSection } from '@/sections/users-section'
import { ProvidersSection } from '@/sections/providers-section'
import { SignInsSection } from '@/sections/sign-ins-section'
import { SettingsSection } from '@/sections/settings-section'
import type { ScopeKind } from '@/scope-state'

export interface Section {
  /** `''` is the index page. */
  path: string
  label: TranslationKey
  icon: LucideIcon
  Component: ComponentType
  /** How the page uses the domain in the top bar. */
  scope: ScopeKind
  /** Manages the mail server Imapio runs, so it is unavailable where Imapio doesn't run one. */
  bundledOnly?: boolean
}

export interface SectionGroup {
  /** `null` for the group that needs no heading (Overview alone). */
  label: TranslationKey | null
  sections: readonly Section[]
}

export const SECTION_GROUPS: readonly SectionGroup[] = [
  {
    label: null,
    sections: [{ path: '', label: 'admin.section.overview', icon: LayoutDashboardIcon, Component: OverviewSection, scope: 'all' }],
  },
  {
    label: 'admin.group.mail',
    sections: [
      { path: 'domains', label: 'admin.section.domains', icon: GlobeIcon, Component: DomainsSection, scope: 'all', bundledOnly: true },
      { path: 'mailboxes', label: 'admin.section.mailboxes', icon: InboxIcon, Component: MailboxesSection, scope: 'domain', bundledOnly: true },
      { path: 'addresses', label: 'admin.section.addresses', icon: AtSignIcon, Component: AddressesSection, scope: 'domain', bundledOnly: true },
      { path: 'outgoing', label: 'admin.section.outgoing', icon: SendHorizontalIcon, Component: OutgoingSection, scope: 'all', bundledOnly: true },
      { path: 'import', label: 'admin.section.import', icon: ImportIcon, Component: ImportSection, scope: 'domain', bundledOnly: true },
    ],
  },
  {
    label: 'admin.group.access',
    sections: [
      { path: 'users', label: 'admin.section.users', icon: UsersIcon, Component: UsersSection, scope: 'all' },
      { path: 'providers', label: 'admin.section.providers', icon: KeyRoundIcon, Component: ProvidersSection, scope: 'none' },
    ],
  },
  {
    label: 'admin.group.server',
    sections: [
      { path: 'deliverability', label: 'admin.section.deliverability', icon: MailCheckIcon, Component: DeliverabilitySection, scope: 'all', bundledOnly: true },
      { path: 'sign-ins', label: 'admin.section.signIns', icon: LogInIcon, Component: SignInsSection, scope: 'all', bundledOnly: true },
      { path: 'activity', label: 'admin.section.activity', icon: ActivityIcon, Component: ActivitySection, scope: 'all' },
      { path: 'settings', label: 'admin.section.settings', icon: SlidersHorizontalIcon, Component: SettingsSection, scope: 'none' },
    ],
  },
  {
    label: 'admin.group.appearance',
    sections: [{ path: 'brand', label: 'admin.section.brand', icon: PaletteIcon, Component: BrandSection, scope: 'domain' }],
  },
]

export const SECTIONS: readonly Section[] = SECTION_GROUPS.flatMap((group) => group.sections)

/** Old addresses of pages that moved, and where they went. */
export const MOVED: ReadonlyArray<{ from: string; to: string }> = [
  { from: 'administrators', to: '/users' },
  { from: 'invitations', to: '/mailboxes?show=invited' },
  { from: 'recovery', to: '/activity' },
]

/** The page showing at `pathname`, or undefined for none. */
export function sectionAt(pathname: string): { section: Section; group: SectionGroup } | undefined {
  const path = pathname.replace(/^\/+|\/+$/g, '')
  for (const group of SECTION_GROUPS) {
    const section = group.sections.find((item) => item.path === path)
    if (section !== undefined) return { section, group }
  }
  return undefined
}
