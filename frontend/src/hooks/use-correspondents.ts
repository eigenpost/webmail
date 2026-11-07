/**
 * The people in an account's recent mail, for address suggestions (specs/021 research
 * R8). Fetched once per account and kept for this page's life (the backend keeps its
 * own list 10 minutes); filtered locally as the person types, so typing stays instant.
 */
import { useEffect, useState } from 'react'
import { fetchCorrespondents } from '@/lib/api'
import type { Correspondent } from '@/lib/api-types'

const byAccount = new Map<string, Promise<Correspondent[]>>()

/** The account's correspondents; empty until loaded, and when loading fails. */
export function useCorrespondents(accountId: string): Correspondent[] {
  const [list, setList] = useState<Correspondent[]>([])
  useEffect(() => {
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
  const q = query.trim().toLowerCase()
  if (q.length < 2) return []
  const out: Correspondent[] = []
  for (const person of list) {
    if (chosen.has(person.address)) continue
    const words = [...person.name.toLowerCase().split(/\s+/), ...person.address.split(/[@._+-]/)]
    if (person.address.startsWith(q) || person.name.toLowerCase().startsWith(q) || words.some((word) => word.startsWith(q))) {
      out.push(person)
      if (out.length === limit) break
    }
  }
  return out
}
