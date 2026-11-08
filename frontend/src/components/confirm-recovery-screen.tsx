import { useEffect, useRef, useState } from 'react'
import { Link } from 'react-router'
import { AuthShell } from '@/components/auth-shell'
import { buttonVariants } from '@/components/ui/button'
import { Notice } from '@/components/ui/notice'
import { ApiError, confirmRecoveryAddress } from '@/lib/api'
import { takeLinkToken } from '@/lib/link-token'

type State = 'working' | 'done' | 'link_invalid' | 'failed'

/** `/confirm-recovery#token=…`: confirms a recovery address from its emailed link. */
export function ConfirmRecoveryScreen() {
  const [token] = useState(takeLinkToken)
  const [state, setState] = useState<State>(token === null ? 'link_invalid' : 'working')
  // A link works once; React may run the effect twice in development.
  const sent = useRef(false)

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
    <AuthShell title="Recovery address">
      <Notice tone={state === 'done' ? 'success' : state === 'working' ? 'neutral' : 'danger'} className="mb-4">
        {state === 'working' && 'Confirming…'}
        {state === 'done' && 'Recovery address confirmed.'}
        {state === 'link_invalid' && 'This link has expired or was already used.'}
        {state === 'failed' && 'Could not confirm the address. Please open the link again.'}
      </Notice>
      <Link to="/" className={buttonVariants({ className: 'w-full' })}>
        Open mail
      </Link>
    </AuthShell>
  )
}
