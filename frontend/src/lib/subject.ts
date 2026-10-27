/**
 * A conversation's subject without reply and forward prefixes (specs/022 contracts/ui.md):
 * `Re: Re: Plan`, `Fwd: Plan`, `AW: Plan` and `Re[2]: Plan` all read `Plan`.
 */

const PREFIX = /^\s*(?:re|fwd?|aw|wg|sv|vs|tr|antw)(?:\s*\[\d+\])?\s*:\s*/i

export function baseSubject(subject: string): string {
  let rest = subject
  for (;;) {
    const next = rest.replace(PREFIX, '')
    if (next === rest) return rest.trim()
    rest = next
  }
}
