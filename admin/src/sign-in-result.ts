/** Not a failure: signed in, or the right password with the second factor asked next (its own attempt follows). */
export function signInFailed(result: string): boolean {
  return result !== 'ok' && result !== 'factorasked'
}
