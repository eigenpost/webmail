/**
 * Who may sign in and which accounts people may add: each list a card, Anyone or Only these with
 * exceptions. A sign-in list that would refuse the signed-in administrator can't be saved.
 */
import { useId, useState } from 'react'
import { PlusIcon } from 'lucide-react'
import type { AccessLists, Setting } from '@imapio/api/types'
import { Button } from '@imapio/ui/components/button'
import { Segmented } from '@/sections/admin-shared'
import { SaveButton, SettingCard } from '@/sections/settings-card'
import { same, useSettingSave } from '@/sections/settings-save'
import { useAdministratorAddress } from '@/setup/setup-address'
import { PatternList } from '@/pattern-list'
import { refusingList } from '@/patterns'
import { useBundled } from '@/app-info-state'
import { useDomains } from '@/domains-state'
import { useT, type TranslationKey } from '@/i18n'

/** The same for the sign-in and add-account lists, in the order people meet them. */
const PLAIN_EXAMPLE = 'example.com, *.example.org, alice@example.net'

/**
 * The list that would refuse the signed-in administrator if `lists` were saved for sign-in, with the
 * bundled server's domains allowed as the server allows them; `null` while who they are, or those
 * domains, aren't known yet.
 */
function useLockout(lists: AccessLists, check: boolean): 'allow' | 'block' | null {
  const address = useAdministratorAddress(null)
  const bundled = useBundled()
  const domains = useDomains().data
  if (!check || address === null || address === '' || bundled === undefined) return null
  if (bundled && domains === null) return null
  return refusingList(lists, address, bundled ? (domains ?? []).map((entry) => entry.domain) : [])
}

export function AccessCard({
  settingKey,
  title,
  setting,
  onSaved,
}: {
  settingKey: 'signIn' | 'addAccount'
  title: TranslationKey
  setting: Setting<AccessLists>
  onSaved: (setting: Setting<AccessLists>) => void
}) {
  const t = useT()
  const id = useId()
  const [value, setValue] = useState<AccessLists>(setting.value)
  const [refused, setRefused] = useState({ allow: false, block: false })
  const { save, busy, error, field, code, clearError } = useSettingSave(settingKey, t(title), onSaved)
  // "Only these" stays chosen while its list is being filled, though an empty list saves as anyone.
  const [only, setOnly] = useState(setting.value.allow.length > 0)
  const [exceptOpen, setExceptOpen] = useState(false)
  const ownDomains = (useDomains().data ?? []).map((entry) => entry.domain)
  const dirty = !same(value, setting.value)
  // Only sign-in can lock the administrator out; the server refuses such a save too.
  const lockout = useLockout(value, settingKey === 'signIn')
  const serverLockout = code === 'signin_locks_you_out' && (field === 'allow' || field === 'block') ? field : null
  const lockedList = lockout ?? serverLockout
  let reason: string | undefined
  if (refused.allow || refused.block) reason = t('admin.patterns.fixEntry')
  else if (lockout !== null) reason = t('admin.settings.locksYouOut')
  else if (only && value.allow.length === 0) reason = t('admin.settings.access.addOne')

  function change(next: AccessLists) {
    setValue(next)
    if (serverLockout !== null) clearError()
  }

  return (
    <form
      noValidate
      onSubmit={(event) => {
        event.preventDefault()
        if (dirty && reason === undefined) void save(value)
      }}
    >
      <SettingCard
        id={id}
        title={t(title)}
        error={serverLockout === null ? error : null}
        errorField={field}
        footer={<SaveButton busy={busy} dirty={dirty} reason={reason} />}
      >
        <Segmented
          label={t(title)}
          value={only ? 'only' : 'any'}
          disabled={busy}
          options={[
            { value: 'any', label: t(settingKey === 'signIn' ? 'admin.settings.access.anyone' : 'admin.settings.access.anyAccount') },
            { value: 'only', label: t('admin.settings.access.onlyThese') },
          ]}
          onChange={(choice) => {
            if (choice === 'any') {
              setOnly(false)
              change({ ...value, allow: [] })
              return
            }
            setOnly(true)
            // A fresh "Only these" starts from this install's own mail domains.
            if (value.allow.length === 0 && ownDomains.length > 0) change({ ...value, allow: ownDomains })
          }}
        />
        {only && (
          <PatternList
            label={t('admin.settings.access.entries')}
            context={t(title)}
            values={value.allow}
            onChange={(allow) => change({ ...value, allow })}
            invalidText={t('admin.patterns.invalid')}
            placeholder={PLAIN_EXAMPLE}
            error={lockedList === 'allow' ? t('admin.settings.locksYouOut') : undefined}
            onInvalidChange={(entry) => setRefused((previous) => ({ ...previous, allow: entry }))}
            disabled={busy}
          />
        )}
        {exceptOpen || value.block.length > 0 ? (
          <PatternList
            label={t('admin.settings.access.except')}
            context={t(title)}
            values={value.block}
            onChange={(block) => change({ ...value, block })}
            invalidText={t('admin.patterns.invalid')}
            placeholder={PLAIN_EXAMPLE}
            autoFocus={exceptOpen && value.block.length === 0}
            error={lockedList === 'block' ? t('admin.settings.locksYouOut') : undefined}
            onInvalidChange={(entry) => setRefused((previous) => ({ ...previous, block: entry }))}
            disabled={busy}
          />
        ) : (
          <Button type="button" variant="outline" className="self-start pointer-coarse:min-h-11" disabled={busy} onClick={() => setExceptOpen(true)}>
            <PlusIcon data-icon="inline-start" />
            {t('admin.settings.access.addExceptions')}
          </Button>
        )}
      </SettingCard>
    </form>
  )
}
