/** The admin app's pages, grouped as the sidebar shows them. Overview is the first page, at `/`. */
import type { ComponentType } from 'react'
import {
  ActivityIcon,
  AtSignIcon,
  GlobeIcon,
  HistoryIcon,
  InboxIcon,
  KeyRoundIcon,
  LayoutDashboardIcon,
  LogInIcon,
  MailCheckIcon,
  PaletteIcon,
  SendIcon,
  SendHorizontalIcon,
  ShieldCheckIcon,
  type LucideIcon,
} from 'lucide-react'
import type { TranslationKey } from '@/i18n'
import { ActivitySection } from '@/sections/activity-section'
import { AddressesSection } from '@/sections/addresses-section'
import { AdministratorsSection } from '@/sections/administrators-section'
import { BrandSection } from '@/sections/brand-section'
import { DeliverabilitySection } from '@/sections/deliverability-section'
import { DomainsSection } from '@/sections/domains-section'
import { InvitationsSection } from '@/sections/invitations-section'
import { MailboxesSection } from '@/sections/mailboxes-section'
import { OutgoingSection } from '@/sections/outgoing-section'
import { OverviewSection } from '@/sections/overview-section'
import { ProvidersSection } from '@/sections/providers-section'
import { AccountRecoverySection } from '@/sections/recovery-section'
import { SignInsSection } from '@/sections/sign-ins-section'

export interface Section {
  /** `''` is the index page. */
  path: string
  label: TranslationKey
  icon: LucideIcon
  Component: ComponentType
}

export interface SectionGroup {
  /** `null` for the group that needs no heading (Overview alone). */
  label: TranslationKey | null
  sections: readonly Section[]
}

export const SECTION_GROUPS: readonly SectionGroup[] = [
  {
    label: null,
    sections: [{ path: '', label: 'admin.section.overview', icon: LayoutDashboardIcon, Component: OverviewSection }],
  },
  {
    label: 'admin.group.mail',
    sections: [
      { path: 'domains', label: 'admin.section.domains', icon: GlobeIcon, Component: DomainsSection },
      { path: 'mailboxes', label: 'admin.section.mailboxes', icon: InboxIcon, Component: MailboxesSection },
      { path: 'addresses', label: 'admin.section.addresses', icon: AtSignIcon, Component: AddressesSection },
      { path: 'outgoing', label: 'admin.section.outgoing', icon: SendHorizontalIcon, Component: OutgoingSection },
    ],
  },
  {
    label: 'admin.group.people',
    sections: [
      { path: 'administrators', label: 'admin.section.administrators', icon: ShieldCheckIcon, Component: AdministratorsSection },
      { path: 'invitations', label: 'admin.section.invitations', icon: SendIcon, Component: InvitationsSection },
      { path: 'recovery', label: 'admin.section.recovery', icon: HistoryIcon, Component: AccountRecoverySection },
    ],
  },
  {
    label: 'admin.group.server',
    sections: [
      { path: 'deliverability', label: 'admin.section.deliverability', icon: MailCheckIcon, Component: DeliverabilitySection },
      { path: 'sign-ins', label: 'admin.section.signIns', icon: LogInIcon, Component: SignInsSection },
      { path: 'activity', label: 'admin.section.activity', icon: ActivityIcon, Component: ActivitySection },
    ],
  },
  {
    label: 'admin.group.appearance',
    sections: [
      { path: 'brand', label: 'admin.section.brand', icon: PaletteIcon, Component: BrandSection },
      { path: 'providers', label: 'admin.section.providers', icon: KeyRoundIcon, Component: ProvidersSection },
    ],
  },
]

export const SECTIONS: readonly Section[] = SECTION_GROUPS.flatMap((group) => group.sections)
