/**
 * Compose in a browser window of its own (`/compose`, `/compose/draft/<uid>`): compose alone, filling the
 * window. `/compose?mailto=<link>` starts the new message from a mail link. The window exists for this
 * message, so it closes once it is sent or discarded, and on Close once its changes are in Drafts. A window
 * the browser won't let the page close (an address pasted into a tab) shows the inbox instead.
 */
import { useEffect, useMemo, useRef, useState } from 'react'
import { useLocation, useNavigate } from 'react-router'
import { ComposeView, type ComposeHandle, type ComposeInitialValues } from '@/components/compose-view'
import { NoticeSlot } from '@eigenpost/ui/components/notice-host'
import { useNotify } from '@eigenpost/ui/lib/notify'
import { useFolders } from '@/hooks/use-folders'
import { useSignatures } from '@/hooks/use-signatures'
import { useT } from '@/i18n'
import { accountAddress } from '@/lib/account-address'
import type { AccountListItem } from '@eigenpost/api/types'
import { brand } from '@eigenpost/session/brand'
import { loadDraft } from '@/lib/draft-loader'
import { folderRole } from '@/lib/folder-role'
import { mailPath } from '@/lib/mail-route'
import { parseMailto } from '@/lib/mailto'
import { composeDraftPath } from '@/lib/read-window'
import { useSaveBeforeUpdate } from '@/lib/update-drafts'

export interface ComposeOnlyWindowProps {
  /** The person's accounts, loaded by the entry above. */
  accounts: AccountListItem[]
  /** The tab's account, one of `accounts`. */
  accountId: string
  /** The draft in the account's Drafts folder to open; a new message without one. */
  draftUid?: number
}

/** Keyed by account and draft, so another address in the same window starts clean. */
export function ComposeOnlyWindow(props: ComposeOnlyWindowProps) {
  return <ComposeOnlyWindowView key={`${props.accountId}\n${props.draftUid ?? ''}`} {...props} />
}

function ComposeOnlyWindowView({ accounts, accountId, draftUid }: ComposeOnlyWindowProps) {
  const t = useT()
  const navigate = useNavigate()
  const location = useLocation()
  const notify = useNotify()

  // A mail link fills the new message once, as plain text. The link leaves the address afterwards,
  // so a reload doesn't fill it again over what the person wrote.
  const [mailtoValues] = useState<ComposeInitialValues | undefined>(() => {
    const link = draftUid === undefined ? new URLSearchParams(location.search).get('mailto') : null
    const fields = link === null ? null : parseMailto(link)
    if (fields === null) return undefined
    return {
      to: fields.to.join(', '),
      cc: fields.cc.join(', '),
      bcc: fields.bcc.join(', '),
      subject: fields.subject,
      body: fields.body,
    }
  })
  const hasMailto = new URLSearchParams(location.search).has('mailto')
  useEffect(() => {
    if (!hasMailto) return
    const params = new URLSearchParams(location.search)
    params.delete('mailto')
    const search = params.toString()
    void navigate({ pathname: location.pathname, search: search === '' ? '' : `?${search}` }, { replace: true })
  }, [hasMailto, location.pathname, location.search, navigate])

  // A draft opens from the account's Drafts folder, found by its role.
  const { data: folders, error: foldersError } = useFolders(draftUid === undefined ? '' : accountId)
  const draftsFolder = folders?.find((folder) => folderRole(folder.name, folder.attributes) === 'drafts')?.name
  const [initialValues, setInitialValues] = useState<ComposeInitialValues | null>(null)
  const [failed, setFailed] = useState(false)
  useEffect(() => {
    if (draftUid === undefined || draftsFolder === undefined) return
    let cancelled = false
    loadDraft(accountId, draftsFolder, draftUid, undefined)
      .then((values) => {
        if (!cancelled) setInitialValues(values)
      })
      .catch((err: unknown) => {
        if (cancelled) return
        console.warn('Opening the draft in its window failed', err)
        setFailed(true)
      })
    return () => {
      cancelled = true
    }
  }, [accountId, draftUid, draftsFolder])
  const noDrafts = draftUid !== undefined && (foldersError !== null || (folders !== null && draftsFolder === undefined))

  const [title, setTitle] = useState<string | null>(null)
  useEffect(() => {
    document.title = title ?? brand.name
  }, [title])
  useEffect(
    () => () => {
      document.title = brand.name
    },
    [],
  )

  // Compose is taken away before the window closes, so its unsaved-changes question doesn't ask about a
  // message that was just sent or discarded.
  const [done, setDone] = useState(false)
  useEffect(() => {
    if (!done) return
    window.close()
    if (!window.closed) void navigate(mailPath('INBOX'), { replace: true })
  }, [done, navigate])

  const composeHandle = useRef<ComposeHandle | null>(null)
  const [dirty, setDirty] = useState(false)

  /**
   * Each save gives the draft a new UID: the address follows it, so a reload opens the draft as saved.
   * Written past the router, which would otherwise open compose afresh. A draft moved to another
   * account by From keeps the address it has.
   */
  function followDraft() {
    const handle = composeHandle.current
    const uid = handle?.draftUid()
    if (handle === null || uid === undefined || handle.draftAccount() !== accountId) return
    const path = composeDraftPath(uid)
    if (window.location.pathname !== path) window.history.replaceState(window.history.state, '', path)
  }

  // An update reload saves the message first. The address names its draft, so the window reloads
  // into it; nothing is left for the mail screen to reopen. A message filled from a mail link is saved
  // even untouched: the link has already left the address.
  useSaveBeforeUpdate(async () => {
    const handle = composeHandle.current
    if (handle === null) return { saved: true, reopen: [] }
    const untouched = mailtoValues !== undefined && handle.draftUid() === undefined
    if (!(await handle.flush({ untouched }))) return { saved: false }
    followDraft()
    return { saved: true, reopen: [] }
  })

  /** Close in compose's header: closes once its changes are in Drafts. */
  function requestClose() {
    const handle = composeHandle.current
    if (handle === null || !dirty) {
      setDone(true)
      return
    }
    void handle.flush().then((saved) => {
      if (saved) setDone(true)
      else notify({ tone: 'danger', text: t('shell.mailbox.draftNotSaved') })
    })
  }

  const activeAccount = accounts.find((account) => account.id === accountId)
  const fromAddress = activeAccount ? accountAddress(activeAccount) : ''
  const { data: signatures } = useSignatures()
  const fromAccounts = useMemo(
    () =>
      accounts.map((account) => ({
        id: account.id,
        address: accountAddress(account),
        newSignatureId: account.newSignatureId,
        replySignatureId: account.replySignatureId,
      })),
    [accounts],
  )

  let view
  if (done) {
    view = null
  } else if (failed || noDrafts) {
    view = (
      <div role="alert" className="flex flex-1 items-center justify-center p-4">
        <p className="text-sm text-muted-foreground">{t('shell.mailbox.draftNotOpened')}</p>
      </div>
    )
  } else if (draftUid !== undefined && initialValues === null) {
    view = (
      <div role="status" className="flex flex-1 items-center justify-center">
        <p className="text-sm text-muted-foreground">{t('common.loading')}</p>
      </div>
    )
  } else {
    view = (
      <div data-compose="" className="flex min-h-0 flex-1 flex-col bg-background">
        <ComposeView
          ref={composeHandle}
          accountId={accountId}
          fromAddress={fromAddress}
          signatures={signatures}
          fromAccounts={fromAccounts}
          initialValues={initialValues ?? mailtoValues}
          onClose={() => setDone(true)}
          // Reached only when the browser kept the window open and it went to the inbox: the
          // scheduled message's Undo brings it back here as a draft.
          onReopenDraft={(draft) => {
            if (draft.accountId === accountId) void navigate(composeDraftPath(draft.uid))
          }}
          onRequestClose={requestClose}
          onSummaryChange={(summary) => setTitle(summary.title)}
          onDirtyChange={(next) => {
            setDirty(next)
            if (!next) followDraft()
          }}
        />
      </div>
    )
  }

  return (
    // The notices are placed against this box, which never scrolls.
    <div className="relative flex h-app min-w-0 flex-col">
      {view}
      <NoticeSlot />
    </div>
  )
}
