/**
 * Settings → Writing: how new messages are written, and the person's named signatures. Each account
 * picks its default signatures on its own page; compose swaps between them.
 */
import { Fragment, useState } from 'react'
import { Link } from 'react-router'
import { PlusIcon } from 'lucide-react'
import { SignatureEditor } from '@/components/signature-editor'
import { PreferenceChoiceRow, ROWS, SettingsGroup, SettingsPage } from '@/components/settings/rows'
import { Button } from '@eigenpost/ui/components/button'
import { Skeleton } from '@eigenpost/ui/components/skeleton'
import { DEFAULT_NOTICE_MS, useNotify } from '@eigenpost/ui/lib/notify'
import { cn } from '@eigenpost/ui/lib/utils'
import { useFound } from '@/hooks/use-found'
import { useSignatures } from '@/hooks/use-signatures'
import { deleteSignature } from '@/lib/api'
import { choice, type Choice } from '@/lib/preference-choices'
import { accountPath, rowAnchor, SETTINGS } from '@/lib/settings-index'
import { accountAddress } from '@/lib/account-address'
import { useAccounts } from '@/hooks/use-accounts'
import type { Signature } from '@eigenpost/api/types'
import { useT } from '@/i18n'

/** As many as the backend keeps. */
const MAX_SIGNATURES = 20

const COMPOSE_FORMAT: Array<Choice<'composeFormat'>> = [
  choice('rich', 'settings.actions.composeFormat.rich'),
  choice('plain', 'settings.actions.composeFormat.plain'),
]

export function WritingSettingsSection() {
  const t = useT()
  const { data, error, refetch } = useSignatures()
  const { data: accounts } = useAccounts()
  const notify = useNotify()
  const found = useFound('signatures')
  // A new, unsaved signature's editor, keyed so a second "New" starts empty.
  const [draftKey, setDraftKey] = useState<number | null>(null)
  // Deleted signatures, hidden while their Undo shows; deleted when it has passed.
  const [hidden, setHidden] = useState<ReadonlySet<string>>(() => new Set())

  function show(id: string) {
    setHidden((prev) => {
      const next = new Set(prev)
      next.delete(id)
      return next
    })
  }

  function handleDelete(signature: Signature) {
    setHidden((prev) => new Set(prev).add(signature.id))
    let undone = false
    const timer = window.setTimeout(() => {
      if (undone) return
      deleteSignature(signature.id)
        .then(() => refetch())
        .catch((err: unknown) => {
          console.warn('signature not deleted', err)
          show(signature.id)
          notify({ tone: 'danger', text: t('settings.signatures.notDeleted') })
        })
    }, DEFAULT_NOTICE_MS)
    notify({
      tone: 'neutral',
      text: t('settings.signatures.deleted'),
      duration: DEFAULT_NOTICE_MS,
      action: {
        label: t('notices.undo'),
        onAction: () => {
          undone = true
          window.clearTimeout(timer)
          show(signature.id)
        },
      },
    })
  }

  const shown = data?.filter((signature) => !hidden.has(signature.id)) ?? null

  return (
    <SettingsPage title={t('settings.section.writing')}>
      <SettingsGroup title={t('settings.group.composing')}>
        <PreferenceChoiceRow setting="composeFormat" field="composeFormat" choices={COMPOSE_FORMAT} />
      </SettingsGroup>

      <section aria-labelledby="settings-signatures" className="flex flex-col gap-2.5">
        <div className="flex flex-wrap items-end justify-between gap-2">
          <div className="flex min-w-0 flex-col gap-0.5">
            <h3 id="settings-signatures" className="text-sm font-semibold">
              {t(SETTINGS.signatures.label)}
            </h3>
            <p className="text-xs text-muted-foreground">
              {t('settings.signatures.defaultsPerAccount')}{' '}
              {accounts?.map((account, index) => (
                <Fragment key={account.id}>
                  {index > 0 && ', '}
                  <Link to={`${accountPath(account.id)}#${rowAnchor('signature')}`} className="underline underline-offset-2 hover:text-foreground">
                    {accountAddress(account)}
                  </Link>
                </Fragment>
              ))}
            </p>
          </div>
          {data !== null && draftKey === null && (
            <Button
              type="button"
              variant="outline"
              size="sm"
              disabled={data.length >= MAX_SIGNATURES}
              onClick={() => setDraftKey(Date.now())}
            >
              <PlusIcon />
              {t('settings.signatures.new')}
            </Button>
          )}
        </div>

        <div {...found} className={cn(ROWS, 'outline-none transition-colors duration-(--motion-slow) data-found:bg-selection')}>
          {data === null && error === null && (
            <div className="p-4" role="status">
              <span className="sr-only">{t('settings.signatures.loading')}</span>
              <Skeleton className="h-40 rounded-lg" />
            </div>
          )}

          {data === null && error !== null && (
            <div role="alert" className="flex items-center gap-3 px-4 py-3 text-sm text-destructive">
              <span className="flex-1">{t('settings.signatures.loadFailed')}</span>
              <Button type="button" variant="outline" size="sm" onClick={refetch}>
                {t('settings.shared.retry')}
              </Button>
            </div>
          )}

          {shown?.map((signature) => (
            <div key={signature.id} className="p-4">
              <SignatureEditor signature={signature} onSaved={refetch} onDelete={handleDelete} onRemoved={refetch} />
            </div>
          ))}
          {draftKey !== null && (
            <div className="p-4">
              <SignatureEditor
                key={`new-${draftKey}`}
                onDelete={() => setDraftKey(null)}
                onSaved={() => {
                  setDraftKey(null)
                  refetch()
                }}
                onRemoved={() => setDraftKey(null)}
              />
            </div>
          )}
          {shown !== null && shown.length === 0 && draftKey === null && (
            <p className="px-4 py-3 text-sm text-muted-foreground">{t('settings.signatures.none')}</p>
          )}
        </div>
      </section>
    </SettingsPage>
  )
}
