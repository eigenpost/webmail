/**
 * New-mail notifications and the tab total while someone is signed in (`hooks/use-notifier.ts`).
 * Keyed by the person, so signing out ends the stream and releases the lock with it.
 */
import { useNotifier } from '@/hooks/use-notifier'
import { useSession } from '@/hooks/use-session'

function SignedInNotifier({ userId }: { userId: string }) {
  useNotifier(userId)
  return null
}

export function Notifier() {
  const { session } = useSession()
  if (session.status !== 'authenticated') return null
  return <SignedInNotifier key={session.userId} userId={session.userId} />
}
