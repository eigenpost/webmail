/** The admin app's pages, in the sidebar's order. */
import type { ComponentType } from 'react'
import { AtSignIcon, GlobeIcon, HistoryIcon, InboxIcon, KeyRoundIcon, PaletteIcon, SendIcon, type LucideIcon } from 'lucide-react'
import type { TranslationKey } from '@/i18n'
import { AddressesSection } from '@/sections/addresses-section'
import { BrandSection } from '@/sections/brand-section'
import { DomainsSection } from '@/sections/domains-section'
import { InvitationsSection } from '@/sections/invitations-section'
import { MailboxesSection } from '@/sections/mailboxes-section'
import { ProvidersSection } from '@/sections/providers-section'
import { AccountRecoverySection } from '@/sections/recovery-section'

export interface Section {
  path: string
  label: TranslationKey
  icon: LucideIcon
  Component: ComponentType
}

export const SECTIONS: readonly Section[] = [
  { path: 'domains', label: 'admin.section.domains', icon: GlobeIcon, Component: DomainsSection },
  { path: 'mailboxes', label: 'admin.section.mailboxes', icon: InboxIcon, Component: MailboxesSection },
  { path: 'addresses', label: 'admin.section.addresses', icon: AtSignIcon, Component: AddressesSection },
  { path: 'brand', label: 'admin.section.brand', icon: PaletteIcon, Component: BrandSection },
  { path: 'providers', label: 'admin.section.providers', icon: KeyRoundIcon, Component: ProvidersSection },
  { path: 'invitations', label: 'admin.section.invitations', icon: SendIcon, Component: InvitationsSection },
  { path: 'recovery', label: 'admin.section.recovery', icon: HistoryIcon, Component: AccountRecoverySection },
]
