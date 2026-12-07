import { useState } from 'react'
import { ApiError, putSetting } from '@eigenpost/api'
import type { OperatorSettingKey, OperatorSettings, OperatorSettingUpdates } from '@eigenpost/api/types'
import { useNotify } from '@eigenpost/ui/lib/notify'
import { adminErrorText } from '@/use-admin'
import { useT } from '@/i18n'

/**
 * Saving one setting: the call, its failure (and the field it names) for the card to show, and the success
 * said once. `errorText` puts a card's own refusals in plain words, with what was sent; otherwise the
 * shared wording is used.
 */
export function useSettingSave<K extends OperatorSettingKey>(
  key: K,
  title: string,
  onSaved: (setting: OperatorSettings[K]) => void,
  errorText?: (err: unknown, sent: OperatorSettingUpdates[K]) => string,
): {
  save: (value: OperatorSettingUpdates[K]) => Promise<boolean>
  busy: boolean
  error: string | null
  /** The field a refused save names, such as `smtp.host`. */
  field: string | null
  /** The refusal's code, such as `signin_locks_you_out`. */
  code: string | null
  clearError: () => void
} {
  const t = useT()
  const notify = useNotify()
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [field, setField] = useState<string | null>(null)
  const [code, setCode] = useState<string | null>(null)
  return {
    busy,
    error,
    field,
    code,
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
        // The shared error type doesn't list the codes only one route answers.
        const refusal: string | undefined = err instanceof ApiError ? err.code : undefined
        setCode(refusal ?? null)
        setError(
          errorText !== undefined
            ? errorText(err, value)
            : refusal === 'signin_locks_you_out'
              ? t('admin.settings.locksYouOut')
              : adminErrorText(err, 'admin.settings.saveFailed'),
        )
        return false
      } finally {
        setBusy(false)
      }
    },
  }
}

/** Whether a card's fields still hold what is stored. */
export function same(a: unknown, b: unknown): boolean {
  return JSON.stringify(a) === JSON.stringify(b)
}
