/**
 * Before anything else, asks whether this install still needs setting up. While it does, every
 * address shows setup and nothing else, resuming at the screen it stopped at; the screens after the
 * first administrator need that administrator signed in, so after a reload they ask for sign-in
 * first. A setup link's code is entered without showing the code screen. Once finished, or when someone else finishes first, the admin app opens as usual.
 */
import { useEffect, useRef, useState, type ReactNode } from 'react'
import { useNavigate, useSearchParams } from 'react-router'
import { ApiError, enterSetupCode, getSetup } from '@eigenpost/api'
import type { SetupState } from '@eigenpost/api/types'
import { LoginScreen } from '@eigenpost/session/login-screen'
import { useSession } from '@eigenpost/session/use-session'
import { Button } from '@eigenpost/ui/components/button'
import { Skeleton } from '@eigenpost/ui/components/skeleton'
import { CodeStep } from '@/setup/code-step'
import { ServerStep } from '@/setup/server-step'
import { AdministratorStep } from '@/setup/administrator-step'
import { SignInStep } from '@/setup/sign-in-step'
import { HostsStep } from '@/setup/hosts-step'
import { ReadyStep } from '@/setup/ready-step'
import { useAdministratorAddress } from '@/setup/setup-address'
import type { SetupScreen } from '@/setup/setup-steps'
import { codeErrorText, isSetupOver } from '@/setup/setup-errors'
import { useT } from '@/i18n'

type GateState = { status: 'loading' } | { status: 'failed' } | { status: 'done' } | { status: 'needed'; setup: SetupState }

function Loading() {
  const t = useT()
  return (
    <div className="flex h-app items-center justify-center" role="status">
      <span className="sr-only">{t('common.loading')}</span>
      <Skeleton className="size-10 rounded-lg" />
    </div>
  )
}

export function SetupGate({ children }: { children: ReactNode }) {
  const t = useT()
  const [state, setState] = useState<GateState>({ status: 'loading' })
  const [round, setRound] = useState(0)

  useEffect(() => {
    let current = true
    getSetup()
      .then((setup) => {
        if (current) setState(setup.needed ? { status: 'needed', setup } : { status: 'done' })
      })
      .catch((err: unknown) => {
        if (!current) return
        // A server from before setup in the browser has no such route: there is nothing to set up.
        if (err instanceof ApiError && err.status === 404) {
          setState({ status: 'done' })
          return
        }
        console.warn('Could not ask whether setup is needed', err)
        setState({ status: 'failed' })
      })
    return () => {
      current = false
    }
  }, [round])

  if (state.status === 'loading') return <Loading />
  if (state.status === 'failed') {
    return (
      <div className="flex h-app flex-col items-center justify-center gap-4" role="alert">
        <p className="text-sm text-muted-foreground">{t('auth.session.unreachable')}</p>
        <Button
          variant="outline"
          onClick={() => {
            setState({ status: 'loading' })
            setRound((value) => value + 1)
          }}
        >
          {t('auth.session.retry')}
        </Button>
      </div>
    )
  }
  if (state.status === 'needed') {
    return <SetupFlow setup={state.setup} onFinished={() => setState({ status: 'done' })} />
  }
  return <>{children}</>
}

function firstScreen(step: SetupState['step']): SetupScreen {
  // A stored `brand` step, from before setup ended at the admin app's addresses, reads as done.
  return step === 'done' || step === 'brand' ? 'ready' : step
}

/** The steps a setup link's code is entered for: the ones before the administrator signs in. */
const CODE_STEPS: ReadonlySet<SetupState['step']> = new Set(['code', 'server', 'administrator'])

/** The way on once the code is taken: the stored step, the mail server when that was the code. */
function afterCode(step: SetupState['step']): SetupScreen {
  return step === 'administrator' ? 'administrator' : 'server'
}

type LinkCode = { status: 'none' } | { status: 'checking' } | { status: 'refused'; error: string }

function SetupFlow({ setup, onFinished }: { setup: SetupState; onFinished: () => void }) {
  const navigate = useNavigate()
  const [params, setParams] = useSearchParams()
  const { session } = useSession()
  // The code a setup link carries, read once and taken out of the address.
  const [linkCode] = useState(() => params.get('code') ?? '')
  const enterLink = linkCode !== '' && CODE_STEPS.has(setup.step)
  const [link, setLink] = useState<LinkCode>(() => (enterLink ? { status: 'checking' } : { status: 'none' }))
  const [screen, setScreen] = useState<SetupScreen>(() => firstScreen(setup.step))
  const [codeNotice, setCodeNotice] = useState<string | null>(null)
  const [administrator, setAdministrator] = useState<string | null>(null)
  const [adminHosts, setAdminHosts] = useState<string[]>([])
  const signedIn = session.status === 'authenticated'
  const address = useAdministratorAddress(signedIn ? administrator : '')
  const t = useT()

  useEffect(() => {
    if (!params.has('code')) return
    setParams(
      (previous) => {
        const next = new URLSearchParams(previous)
        next.delete('code')
        return next
      },
      { replace: true },
    )
  }, [params, setParams])

  /** Setup was finished elsewhere: on to sign-in. */
  function over() {
    onFinished()
    void navigate('/login', { replace: true })
  }
  // The link's code is entered once, though `over` changes as the address does.
  const overRef = useRef(over)
  useEffect(() => {
    overRef.current = over
  })

  // The link's code is entered at once; the code screen shows only when it is refused.
  useEffect(() => {
    if (!enterLink) return
    let current = true
    enterSetupCode(linkCode).then(
      () => {
        if (!current) return
        setScreen(afterCode(setup.step))
        setLink({ status: 'none' })
      },
      (err: unknown) => {
        if (!current) return
        if (isSetupOver(err)) {
          overRef.current()
          return
        }
        setScreen('code')
        setLink({ status: 'refused', error: codeErrorText(err) })
      },
    )
    return () => {
      current = false
    }
  }, [enterLink, linkCode, setup.step])

  function codeNeeded() {
    setCodeNotice(t('admin.setup.code.again'))
    setScreen('code')
  }

  if (link.status === 'checking') return <Loading />

  switch (screen) {
    case 'code':
      return (
        <CodeStep
          initialCode={linkCode}
          initialError={link.status === 'refused' ? link.error : null}
          notice={codeNotice}
          onOver={over}
          onEntered={() => {
            setCodeNotice(null)
            setScreen(afterCode(setup.step))
          }}
        />
      )
    case 'server':
      return <ServerStep bundled={setup.bundled} onOver={over} onCodeNeeded={codeNeeded} onDone={() => setScreen('administrator')} />
    case 'administrator':
      return (
        <AdministratorStep
          bundled={setup.bundled}
          passwordMinLength={setup.passwordMinLength ?? null}
          onOver={over}
          onCodeNeeded={codeNeeded}
          onBack={() => setScreen('server')}
          onDone={(typed) => {
            setAdministrator(typed)
            setScreen('signin')
          }}
        />
      )
  }

  // The rest is done as the administrator, through the admin routes.
  if (session.status === 'loading') return <Loading />
  if (!signedIn) return <LoginScreen forgotPassword={false} providers={false} />

  switch (screen) {
    case 'signin':
      return <SignInStep address={address} onDone={() => setScreen('hosts')} />
    case 'hosts':
      return (
        <HostsStep
          address={address}
          bundled={setup.bundled}
          addresses={setup.publicAddresses}
          onBack={() => setScreen('signin')}
          onDone={(hosts) => {
            setAdminHosts(hosts)
            setScreen('ready')
          }}
        />
      )
    case 'ready':
      return (
        <ReadyStep
          bundled={setup.bundled}
          hosts={adminHosts}
          onOpen={() => {
            onFinished()
            void navigate('/', { replace: true })
          }}
        />
      )
  }
}
