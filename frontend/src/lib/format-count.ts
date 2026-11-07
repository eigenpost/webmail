/** Message counts as shown, in the browser's locale. */
const COUNT_FORMAT = new Intl.NumberFormat()

/** "1,234". */
export function formatCount(count: number): string {
  return COUNT_FORMAT.format(count)
}

/** "1 message" / "1,234 messages". */
export function formatMessages(count: number): string {
  return `${formatCount(count)} ${count === 1 ? 'message' : 'messages'}`
}
