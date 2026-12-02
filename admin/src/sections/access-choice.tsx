/** Anyone or Only these, with exceptions: who may connect an assistant. */
import { useState } from 'react'
import { PlusIcon } from 'lucide-react'
import type { AccessLists } from '@imapio/api/types'
import { Button } from '@imapio/ui/components/button'
import { Segmented } from '@/sections/admin-shared'
import { PatternList } from '@/pattern-list'
import { useDomains } from '@/domains-state'
import { useT } from '@/i18n'

/** What an entry looks like. */
const PLAIN_EXAMPLE = 'example.com, *.example.org, alice@example.net'

/**
 * Anyone or Only these, the list of those, and exceptions behind "Add exceptions": the shape a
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
