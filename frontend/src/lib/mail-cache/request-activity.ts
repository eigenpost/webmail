/**
 * When background fetching may run: not while something the person asked for
 * is loading, and not while the connection is down. `lib/api.ts` (through the client's request hooks) counts every mail request
 * except the event stream and background ones; a message being opened also counts until its
 * body has arrived. `ConnectionProvider` reports the connection.
 */
let asking = 0
let connectionDown = false
const waiting = new Set<() => void>()

function wake() {
  const woken = [...waiting]
  waiting.clear()
  for (const resolve of woken) resolve()
}

/** Something the person asked for started; call the answer once when it has finished. */
export function beginAsking(): () => void {
  asking += 1
  let finished = false
  return () => {
    if (finished) return
    finished = true
    asking -= 1
    if (asking === 0) wake()
  }
}

export function setConnectionDown(down: boolean) {
  connectionDown = down
  if (!down) wake()
}

export function backgroundMayRun(): boolean {
  return asking === 0 && !connectionDown
}

/** Settles at the next chance to run, or on `wakeWaiting`; check `backgroundMayRun` again. */
export function nextBackgroundChance(): Promise<void> {
  return new Promise((resolve) => waiting.add(resolve))
}

/** Lets a cancelled run stop waiting. */
export function wakeWaiting() {
  wake()
}
