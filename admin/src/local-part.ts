/** The part of an address before the @ as a mailbox name takes it: letters, digits and the usual marks, dots between. */
const LOCAL_PART = /^[A-Za-z0-9!#$%&'*+/=?^_`{|}~-]+(\.[A-Za-z0-9!#$%&'*+/=?^_`{|}~-]+)*$/

export function validLocalPart(name: string): boolean {
  return name.length <= 64 && LOCAL_PART.test(name)
}
