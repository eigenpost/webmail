import { useState } from 'react'
import { ApiError, putSetting } from '@imapio/api'
import type { OperatorSettingKey, OperatorSettings, OperatorSettingUpdates } from '@imapio/api/types'
import { useNotify } from '@imapio/ui/lib/notify'
import { adminErrorText } from '@/use-admin'
import { useT } from '@/i18n'

/** Saving one setting: the call, its failure (and the field it names) for the card to show, and the success said once. */
export function useSettingSave<K extends OperatorSettingKey>(
  key: K,
  title: string,
  onSaved: (setting: OperatorSettings[K]) => void,
): {
  save: (value: OperatorSettingUpdates[K]) => Promise<boolean>
  busy: boolean
  error: string | null
  /** The field a refused save names, such as `smtp.host`. */
  field: string | null
  clearError: () => void
} {
  const t = useT()
  const notify = useNotify()
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [field, setField] = useState<string | null>(null)
  return {
    busy,
    error,
    field,
    clearError: () => setError(null),
    save: async (value) => {
      const startedAt = Date.now()
      setBusy(true)
      setError(null)
      try {
        const next = await putSetting(key, value)
        notify({ tone: 'success', text: t('admin.settings.saved', { setting: title }), startedAt })
        onSaved(next)
        return true
      } catch (err) {
        setField(err instanceof ApiError ? (err.field ?? null) : null)
        setError(adminErrorText(err, 'admin.settings.saveFailed'))
        return false
      } finally {
        setBusy(false)
      }
    },
  }
}
