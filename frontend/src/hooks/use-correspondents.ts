/**
 * The people in an account's recent mail, for address suggestions. Fetched once per account and kept for this page's life (the backend keeps its
 * own list 10 minutes); filtered locally as the person types, so typing stays instant.
 */
import { useEffect, useState } from 'react'
import { fetchCorrespondents } from '@/lib/api'
import type { Correspondent } from '@eigenpost/api/types'
import { lowerText } from '@eigenpost/i18n/locale-text'

const byAccount = new Map<string, Promise<Correspondent[]>>()

/** The account's correspondents; empty until loaded, when loading fails, and without an account
 * (a linked calendar account has no mail). */
export function useCorrespondents(accountId: string | null): Correspondent[] {
  const [list, setList] = useState<Correspondent[]>([])
  useEffect(() => {
    if (accountId === null) return
    let request = byAccount.get(accountId)
    if (request === undefined) {
      request = fetchCorrespondents(accountId)
      byAccount.set(accountId, request)
    }
    let current = true
    request
      .then((loaded) => {
        if (current) setList(loaded)
      })
      .catch((err: unknown) => {
        // No suggestions; typing addresses works as before. The next compose tries again.
        console.warn('suggestions: correspondents not loaded', err)
        byAccount.delete(accountId)
      })
    return () => {
      current = false
    }
  }, [accountId])
  return list
}

/** Up to `limit` correspondents matching `query` (two or more characters) at the start of
 * a word of the name or address, in the server's order (written to most, then received
 * from most), leaving out addresses already chosen. */
export function suggest(list: Correspondent[], query: string, chosen: ReadonlySet<string>, limit = 8): Correspondent[] {
  // Names lowercase by the active language (Turkish I/ı, İ/i); addresses are ASCII and lowercase plainly.
  const typed = query.trim()
  const q = lowerText(typed)
  const qAddress = typed.toLowerCase()
  if (typed.length < 2) return []
  const out: Correspondent[] = []
  for (const person of list) {
    if (chosen.has(person.address)) continue
    const name = lowerText(person.name)
    const nameWords = name.split(/\s+/)
    const addressWords = person.address.split(/[@._+-]/)
    if (
      person.address.startsWith(qAddress) ||
      name.startsWith(q) ||
      nameWords.some((word) => word.startsWith(q)) ||
      addressWords.some((word) => word.startsWith(qAddress))
    ) {
      out.push(person)
      if (out.length === limit) break
    }
  }
  return out
}
