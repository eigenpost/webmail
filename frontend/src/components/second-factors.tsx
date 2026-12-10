/**
 * Settings → Security → Second factor, for a mailbox on the bundled server, which keeps the factors so
 * they guard every way in: its authenticator apps, passkeys and email code (name, kind, added, last used),
 * how many recovery codes are left, and Add, Remove and New codes, each after verifying. Removing the last
 * one where the domain requires a factor is refused, and says so. An email code without a confirmed recovery
 * address first asks where codes go.
 */
import { useId, useState } from 'react'
import type { AddedFactor, Factor, FactorList, FactorType } from '@eigenpost/api/types'
import { passkeysAvailable } from '@eigenpost/session/passkey'
import { Button } from '@eigenpost/ui/components/button'
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@eigenpost/ui/components/dialog'
import { Notice } from '@eigenpost/ui/components/notice'
import { Skeleton } from '@eigenpost/ui/components/skeleton'
import { StatusBadge } from '@eigenpost/ui/components/status-badge'
import { UnavailableIf } from '@eigenpost/ui/components/unavailable'
import { useNotify } from '@eigenpost/ui/lib/notify'
import { formatFullDate, formatMessageDate } from '@eigenpost/i18n/format-date'
import { EmailEnroll, PasskeyEnroll, RecoveryCodesView, TotpEnroll } from '@/components/factor-enroll'
import { VerifyDialog, VerifySteps, type VerifiedStep } from '@/components/verify-dialog'
import { useOfflineReason } from '@/context/connection-context'
import { useClock } from '@/hooks/use-clock'
import { useOnce } from '@/hooks/use-once'
import {
  ApiError,
  removeFactor,
  renewFactorRecoveryCodes,
  startEmailFactor,
  startPasskeyFactor,
  startTotpFactor,
  type VerifyAction,
} from '@/lib/api'
import { needsReverifying } from '@/lib/reverify'
import { t as translate, useT, type TranslationKey } from '@/i18n'

const TYPE_LABEL: Record<FactorType, TranslationKey> = {
  totp: 'settings.factors.type.totp',
  passkey: 'settings.factors.type.passkey',
  email: 'settings.factors.type.email',
}

const ADD_LABEL: Record<FactorType, TranslationKey> = {
  totp: 'settings.factors.addApp',
  passkey: 'settings.factors.addPasskey',
  email: 'settings.factors.addEmail',
}

/** The recovery address as Settings → Security loaded it: `current` null until it answers, `reason` when it can't. */
export interface RecoveryAddressState {
  current: { address: string | null; pending: string | null } | null
  reason: string | null
}

type Dialogs = { kind: 'add'; type: FactorType } | { kind: 'remove'; factor: Factor } | { kind: 'codes' } | null

export function SecondFactorsSection({
  list,
  recovery,
  onChanged,
}: {
  list: FactorList
  recovery: RecoveryAddressState
  onChanged: () => void
}) {
  const t = useT()
  const id = useId()
  const offlineReason = useOfflineReason()
  const [dialog, setDialog] = useState<Dialogs>(null)
  // The one being removed stays named while its dialog animates closed.
  const [removing, setRemoving] = useState<Factor | null>(null)
  const passkeyReason = passkeysAvailable() ? offlineReason : t('auth.passkey.unsupported')
  // One email code per person; it needs outgoing mail, as the recovery address does.
  const emailReason =
    offlineReason ?? (list.factors.some((factor) => factor.type === 'email') ? t('settings.factors.emailAdded') : (recovery.reason ?? undefined))
  // The mail server refuses to remove the only factor where one is required; say so before asking for a code.
  const lastRequired = list.required && list.factors.length === 1 ? t('settings.factors.lastFactor') : undefined
  // With none yet, adding the first one is turning the second factor on.
  const addAction: VerifyAction = list.factors.length === 0 ? 'two_factor_on' : 'two_factor_manage'
  const close = (open: boolean) => {
    if (!open) setDialog(null)
  }

  return (
    <section className="flex max-w-2xl flex-col gap-3" aria-labelledby={`${id}-title`}>
      <div className="mt-4 flex flex-wrap items-center gap-2">
        <h3 id={`${id}-title`} className="text-base font-semibold">
          {t('settings.factors.title')}
        </h3>
        {list.required && <StatusBadge tone="neutral">{t('settings.factors.required')}</StatusBadge>}
      </div>

      <ul className="flex flex-col divide-y rounded-lg border">
        {list.factors.length === 0 && <li className="px-4 py-3 text-sm text-muted-foreground">{t('settings.factors.none')}</li>}
        {list.factors.map((factor) => (
          <FactorRow
            key={factor.id}
            factor={factor}
            removeReason={lastRequired ?? offlineReason}
            onRemove={() => {
              setRemoving(factor)
              setDialog({ kind: 'remove', factor })
            }}
          />
        ))}
        {list.factors.length > 0 && (
          <li className="flex flex-col gap-2 px-4 py-3 sm:flex-row sm:items-center sm:justify-between sm:gap-4">
            <div className="flex min-w-0 flex-col gap-0.5">
              <span className="text-sm font-medium">{t('settings.factors.recoveryCodes')}</span>
              <span className="text-xs text-muted-foreground">{list.recoveryCodesLeft > 0 ? t('settings.factors.codesLeft', { count: list.recoveryCodesLeft }) : t('settings.factors.none')}</span>
            </div>
            <div className="shrink-0">
              <UnavailableIf reason={offlineReason}>
                <Button type="button" variant="outline" size="sm" className="pointer-coarse:h-11" onClick={() => setDialog({ kind: 'codes' })}>
                  {t('settings.factors.newCodes')}
                </Button>
              </UnavailableIf>
            </div>
          </li>
        )}
      </ul>

      <div className="flex flex-wrap gap-2">
        <UnavailableIf reason={offlineReason}>
          <Button type="button" variant="outline" size="sm" className="pointer-coarse:h-11" onClick={() => setDialog({ kind: 'add', type: 'totp' })}>
            {t('settings.factors.addApp')}
          </Button>
        </UnavailableIf>
        <UnavailableIf reason={passkeyReason}>
          <Button type="button" variant="outline" size="sm" className="pointer-coarse:h-11" onClick={() => setDialog({ kind: 'add', type: 'passkey' })}>
            {t('settings.factors.addPasskey')}
          </Button>
        </UnavailableIf>
        <UnavailableIf reason={emailReason}>
          <Button
            type="button"
            variant="outline"
            size="sm"
            className="pointer-coarse:h-11"
            disabled={recovery.current === null && recovery.reason === null}
            onClick={() => setDialog({ kind: 'add', type: 'email' })}
          >
            {t('settings.factors.addEmail')}
          </Button>
        </UnavailableIf>
      </div>

      <AddFactorDialog
        type={dialog?.kind === 'add' ? dialog.type : null}
        action={addAction}
        askAddress={recovery.current?.address === null}
        onAdded={onChanged}
        onClose={() => setDialog(null)}
      />
      <VerifyDialog
        open={dialog?.kind === 'remove'}
        onOpenChange={close}
        action="two_factor_manage"
        title={t('settings.factors.removeTitle', { name: removing?.name ?? '' })}
      >
        {(step) => removing !== null && <RemoveStep step={step} factor={removing} onRemoved={onChanged} />}
      </VerifyDialog>
      <VerifyDialog open={dialog?.kind === 'codes'} onOpenChange={close} action="two_factor_manage" title={t('settings.factors.newCodesTitle')}>
        {(step) => <NewCodesStep step={step} onMade={onChanged} />}
      </VerifyDialog>
    </section>
  )
}

function FactorRow({ factor, removeReason, onRemove }: { factor: Factor; removeReason: string | undefined; onRemove: () => void }) {
  const t = useT()
  const clock = useClock()
  return (
    <li className="flex flex-col gap-2 px-4 py-3 sm:flex-row sm:items-center sm:justify-between sm:gap-4">
      <div className="flex min-w-0 flex-col gap-0.5">
        <div className="flex flex-wrap items-center gap-2">
          <span className="min-w-0 text-sm font-medium break-words">{factor.name}</span>
          <StatusBadge tone="neutral">{t(TYPE_LABEL[factor.type])}</StatusBadge>
        </div>
        <span className="text-xs break-words text-muted-foreground">
          <time dateTime={factor.createdAt} title={formatFullDate(factor.createdAt, undefined, clock)}>
            {t('settings.factors.addedOn', { date: formatMessageDate(factor.createdAt, undefined, undefined, clock) })}
          </time>
          {' · '}
          {factor.lastUsedAt === null ? (
            t('settings.factors.neverUsed')
          ) : (
            <time dateTime={factor.lastUsedAt} title={formatFullDate(factor.lastUsedAt, undefined, clock)}>
              {t('settings.factors.lastUsed', { date: formatMessageDate(factor.lastUsedAt, undefined, undefined, clock) })}
            </time>
          )}
        </span>
      </div>
      <div className="shrink-0">
        <UnavailableIf reason={removeReason}>
          <Button
            type="button"
            variant="outline"
            size="sm"
            className="pointer-coarse:h-11"
            aria-label={t('settings.factors.removeNamed', { name: factor.name })}
            onClick={onRemove}
          >
            {t('settings.factors.remove')}
          </Button>
        </UnavailableIf>
      </div>
    </li>
  )
}

/** Add: verifying, then the app's QR code, the browser's passkey or the emailed code, then the recovery codes when it is the first. */
function AddFactorDialog({
  type,
  action,
  askAddress,
  onAdded,
  onClose,
}: {
  type: FactorType | null
  action: VerifyAction
  /** No confirmed recovery address: an email code asks where codes go first. */
  askAddress: boolean
  onAdded: () => void
  onClose: () => void
}) {
  const t = useT()
  const notify = useNotify()
  // The kind stays while the dialog animates closed.
  const [shownType, setShownType] = useState<FactorType>('totp')
  if (type !== null && type !== shownType) setShownType(type)
  const [codes, setCodes] = useState<string[] | null>(null)

  function close() {
    setCodes(null)
    onClose()
  }

  function added({ factor, recoveryCodes }: AddedFactor) {
    onAdded()
    if (recoveryCodes !== null && recoveryCodes.length > 0) {
      setCodes(recoveryCodes)
      return
    }
    notify({ tone: 'success', text: translate('settings.factors.added', { name: factor.name }) })
    close()
  }

  return (
    <Dialog
      open={type !== null}
      // A stray click beside the recovery codes would lose them for good; Done, Esc and the close button still close.
      disablePointerDismissal={codes !== null}
      onOpenChange={(next) => {
        if (!next) close()
      }}
    >
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>
            {codes !== null ? t('settings.factors.recoveryCodes') : t(ADD_LABEL[shownType])}
          </DialogTitle>
        </DialogHeader>
        {codes !== null ? (
          <RecoveryCodesView codes={codes} doneLabel={t('settings.factors.done')} onDone={close} />
        ) : (
          <VerifySteps action={action} close={close}>
            {(step) =>
              shownType === 'totp' ? (
                <TotpEnroll start={() => startTotpFactor(step.grant)} onAdded={added} onRefused={(err) => needsReverifying(err, step)} />
              ) : shownType === 'passkey' ? (
                <PasskeyEnroll start={() => startPasskeyFactor(step.grant)} onAdded={added} onRefused={(err) => needsReverifying(err, step)} />
              ) : (
                <EmailEnroll
                  start={(address) => startEmailFactor(step.grant, address)}
                  askAddress={askAddress}
                  onAdded={added}
                  onRefused={(err) => needsReverifying(err, step)}
                />
              )
            }
          </VerifySteps>
        )}
      </DialogContent>
    </Dialog>
  )
}

function Working({ label }: { label: string }) {
  return (
    <div role="status" className="flex flex-col gap-2">
      <span className="sr-only">{label}</span>
      <Skeleton className="h-9 w-full" />
    </div>
  )
}

function RemoveStep({ step, factor, onRemoved }: { step: VerifiedStep; factor: Factor; onRemoved: () => void }) {
  const t = useT()
  const notify = useNotify()
  const [error, setError] = useState<string | null>(null)

  useOnce(() => {
    const startedAt = Date.now()
    removeFactor(factor.id, step.grant)
      .then(() => {
        notify({ tone: 'success', text: translate('settings.factors.removed', { name: factor.name }), startedAt })
        onRemoved()
        step.close()
      })
      .catch((err: unknown) => {
        if (needsReverifying(err, step)) return
        if (err instanceof ApiError && err.code === 'not_found') {
          // Already gone is what was asked for.
          onRemoved()
          step.close()
          return
        }
        setError(
          err instanceof ApiError && err.code === 'last_factor'
            ? translate('settings.factors.lastFactor')
            : err instanceof ApiError && err.message
              ? err.message
              : translate('settings.factors.removeFailed'),
        )
      })
  })

  return error !== null ? <Notice tone="danger">{error}</Notice> : <Working label={t('settings.factors.removing')} />
}

function NewCodesStep({ step, onMade }: { step: VerifiedStep; onMade: () => void }) {
  const t = useT()
  const [codes, setCodes] = useState<string[] | null>(null)
  const [error, setError] = useState<string | null>(null)

  useOnce(() => {
    renewFactorRecoveryCodes(step.grant)
      .then(({ recoveryCodes }) => {
        setCodes(recoveryCodes)
        onMade()
      })
      .catch((err: unknown) => {
        if (!needsReverifying(err, step)) setError(translate('settings.factors.codesFailed'))
      })
  })

  if (codes !== null) return <RecoveryCodesView codes={codes} doneLabel={t('settings.factors.done')} onDone={step.close} />
  return error !== null ? <Notice tone="danger">{error}</Notice> : <Working label={t('settings.factors.makingCodes')} />
}
