import { useEffect, useRef, useState } from 'react'
import { Link } from 'react-router'
import { AuthShell } from '@eigenpost/session/auth-shell'
import { buttonVariants } from '@eigenpost/ui/components/button'
import { Notice } from '@eigenpost/ui/components/notice'
import { useT } from '@/i18n'
import { ApiError, confirmRecoveryAddress } from '@/lib/api'
import { takeLinkToken } from '@/lib/link-token'

type State = 'working' | 'done' | 'link_invalid' | 'failed'

/** `/confirm-recovery#token=…`: confirms a recovery address from its emailed link. */
export function ConfirmRecoveryScreen() {
  const [token] = useState(takeLinkToken)
  const [state, setState] = useState<State>(token === null ? 'link_invalid' : 'working')
  // A link works once; React may run the effect twice in development.
  const sent = useRef(false)
  const t = useT()

  useEffect(() => {
    if (token === null || sent.current) return
    sent.current = true
    confirmRecoveryAddress(token)
      .then(() => setState('done'))
      .catch((err: unknown) => {
        setState(err instanceof ApiError && err.code === 'link_invalid' ? 'link_invalid' : 'failed')
      })
  }, [token])

  return (
    <AuthShell title={t('auth.recovery.title')}>
      <Notice tone={state === 'done' ? 'success' : state === 'working' ? 'neutral' : 'danger'} className="mb-4">
        {state === 'working' && t('auth.recovery.confirming')}
        {state === 'done' && t('auth.recovery.confirmed')}
        {state === 'link_invalid' && t('auth.errors.linkInvalid')}
        {state === 'failed' && t('auth.recovery.failed')}
      </Notice>
      <Link to="/" className={buttonVariants({ className: 'w-full' })}>
        {t('auth.recovery.openMail')}
      </Link>
    </AuthShell>
  )
}
