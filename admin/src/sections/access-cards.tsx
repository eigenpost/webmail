/**
 * Who may sign in and which accounts people may add: each list a card, Anyone or Only these with
 * exceptions (`AccessChoice`, which Assistants shares). A sign-in list that would refuse the signed-in administrator can't be saved.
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
        anchor={settingKey === 'signIn' ? 'sign-in' : 'add-account'}
        title={t(title)}
        error={serverLockout === null ? error : null}
        errorField={field}
        footer={<SaveButton busy={busy} dirty={dirty} reason={reason} />}
      >
        <AccessChoice
          label={t(title)}
          anyLabel={t(settingKey === 'signIn' ? 'admin.settings.access.anyone' : 'admin.settings.access.anyAccount')}
          value={value}
          onChange={change}
          only={only}
          onOnlyChange={setOnly}
          onRefusedChange={(list, entry) => setRefused((previous) => ({ ...previous, [list]: entry }))}
          lockedList={lockedList}
          disabled={busy}
        />
      </SettingCard>
    </form>
  )
}

/**
 * Anyone or Only these, the list of those, and exceptions behind "Add exceptions": the shape every
 * who-may list takes. `only` is the caller's, so it can tell an "Only these" still being filled.
 */
export function AccessChoice({
  label,
  anyLabel,
  value,
  onChange,
  only,
  onOnlyChange,
  onRefusedChange,
  lockedList = null,
  disabled,
  off,
}: {
  label: string
  anyLabel: string
  value: AccessLists
  onChange: (value: AccessLists) => void
  only: boolean
  onOnlyChange: (only: boolean) => void
  onRefusedChange: (list: 'allow' | 'block', refused: boolean) => void
  lockedList?: 'allow' | 'block' | null
  disabled: boolean
  /** A third answer, "No one", for a feature that can be turned off as a whole. */
  off?: { label: string; on: boolean; onChange: (on: boolean) => void }
}) {
  const t = useT()
  const [exceptOpen, setExceptOpen] = useState(false)
  // The list as it was before Anyone, so choosing Only these again brings it back.
  const [kept, setKept] = useState<string[]>([])
  const ownDomains = (useDomains().data ?? []).map((entry) => entry.domain)
  const isOff = off !== undefined && !off.on
  let choice = only ? 'only' : 'any'
  if (isOff) choice = 'off'
  return (
    <div className="flex min-w-0 flex-col gap-4">
      <Segmented
        label={label}
        value={choice}
        disabled={disabled}
        options={[
          { value: 'any', label: anyLabel },
          { value: 'only', label: t('admin.settings.access.onlyThese') },
          ...(off === undefined ? [] : [{ value: 'off', label: off.label }]),
        ]}
        onChange={(choice) => {
          if (choice === 'off') {
            off?.onChange(false)
            return
          }
          if (isOff) off?.onChange(true)
          if (choice === 'any') {
            if (value.allow.length > 0) setKept(value.allow)
            onOnlyChange(false)
            onChange({ ...value, allow: [] })
            return
          }
          onOnlyChange(true)
          // Back to the list given before Anyone; a fresh "Only these" starts from this install's own mail domains.
          if (value.allow.length === 0 && kept.length > 0) onChange({ ...value, allow: kept })
          else if (value.allow.length === 0 && ownDomains.length > 0) onChange({ ...value, allow: ownDomains })
        }}
      />
      {only && !isOff && (
        <PatternList
          label={t('admin.settings.access.entries')}
          context={label}
          values={value.allow}
          onChange={(allow) => onChange({ ...value, allow })}
          invalidText={t('admin.patterns.invalid')}
          placeholder={PLAIN_EXAMPLE}
          error={lockedList === 'allow' ? t('admin.settings.locksYouOut') : undefined}
          onInvalidChange={(entry) => onRefusedChange('allow', entry)}
          disabled={disabled}
        />
      )}
      {isOff ? null : exceptOpen || value.block.length > 0 ? (
        <PatternList
          label={t('admin.settings.access.except')}
          context={label}
          values={value.block}
          onChange={(block) => onChange({ ...value, block })}
          invalidText={t('admin.patterns.invalid')}
          placeholder={PLAIN_EXAMPLE}
          autoFocus={exceptOpen && value.block.length === 0}
          error={lockedList === 'block' ? t('admin.settings.locksYouOut') : undefined}
          onInvalidChange={(entry) => onRefusedChange('block', entry)}
          disabled={disabled}
        />
      ) : (
        <Button type="button" variant="outline" className="self-start pointer-coarse:min-h-11" disabled={disabled} onClick={() => setExceptOpen(true)}>
          <PlusIcon data-icon="inline-start" />
          {t('admin.settings.access.addExceptions')}
        </Button>
      )}
    </div>
  )
}
