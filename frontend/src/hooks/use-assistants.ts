/**
 * `useAssistants` loads the person's assistant connections once for the Settings page: the page
 * needs the answer to know whether to list the section at all (the operator can turn assistants
 * off), and the section shows the same list, so one request serves both.
 */
import { useCallback, useEffect, useState } from 'react'
import { ApiError, listAssistants } from '@/lib/api'
import type { AssistantConnection, AssistantList } from '@eigenpost/api/types'

export interface UseAssistantsResult {
  data: AssistantList | null
  error: Error | null
  /** The operator turned assistants off for this person: no section. */
  off: boolean
  refetch: () => void
  /** Puts a connection the server just answered with in place of the listed one, or first when new. */
  replace: (connection: AssistantConnection) => void
  remove: (id: string) => void
}

export function useAssistants(): UseAssistantsResult {
  const [data, setData] = useState<AssistantList | null>(null)
  const [error, setError] = useState<Error | null>(null)
  const [off, setOff] = useState(false)
  const [version, setVersion] = useState(0)

  const refetch = useCallback(() => setVersion((v) => v + 1), [])

  useEffect(() => {
    let current = true
    setError(null)
    listAssistants()
      .then((list) => {
        if (!current) return
        setData(list)
        setOff(false)
      })
      .catch((err: unknown) => {
        if (!current) return
        if (err instanceof ApiError && err.code === 'assistants_off') {
          setOff(true)
          setData(null)
        } else {
          setError(err instanceof Error ? err : new Error(String(err)))
        }
      })
    return () => {
      current = false
    }
  }, [version])

  const replace = useCallback((connection: AssistantConnection) => {
    setData((prev) => {
      if (prev === null) return prev
      const listed = prev.connections.some((item) => item.id === connection.id)
      return {
        ...prev,
        connections: listed
          ? prev.connections.map((item) => (item.id === connection.id ? connection : item))
          : [connection, ...prev.connections],
      }
    })
  }, [])

  const remove = useCallback((id: string) => {
    setData((prev) => (prev === null ? prev : { ...prev, connections: prev.connections.filter((item) => item.id !== id) }))
  }, [])

  return { data, error, off, refetch, replace, remove }
}
