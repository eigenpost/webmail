// The message a tapped notification opens, handed from the service worker to the page. It lives in
// IndexedDB because the worker may open a new window that can't receive a message yet. Only APIs that
// workers and pages share are used here, so both builds check this one file.

/** What a tapped notification opens: one message, or a folder when several arrived at once. */
export interface PushTarget {
  accountId: string
  folder: string
  uid?: number
  uidValidity?: number
}

export const PUSH_DATABASE = 'imapio-push' // Stored name, kept from before the rename.
const STORE = 'open'
const KEY = 'open'

function openDatabase(): Promise<IDBDatabase> {
  return new Promise((resolve, reject) => {
    const request = indexedDB.open(PUSH_DATABASE, 1)
    request.onupgradeneeded = () => {
      request.result.createObjectStore(STORE)
    }
    request.onsuccess = () => resolve(request.result)
    request.onerror = () => reject(request.error ?? new Error('Could not open the push store'))
  })
}

/** Whether `value` has a target's shape; what comes back from storage or a push is checked first. */
export function isPushTarget(value: unknown): value is PushTarget {
  if (typeof value !== 'object' || value === null) return false
  const target = value as Record<string, unknown>
  return (
    typeof target.accountId === 'string' &&
    typeof target.folder === 'string' &&
    (target.uid === undefined || typeof target.uid === 'number') &&
    (target.uidValidity === undefined || typeof target.uidValidity === 'number')
  )
}

/** Keeps `target` as the one message to open, replacing any earlier one. */
export async function putPushTarget(target: PushTarget): Promise<void> {
  const db = await openDatabase()
  try {
    await new Promise<void>((resolve, reject) => {
      const transaction = db.transaction(STORE, 'readwrite')
      transaction.objectStore(STORE).put(target, KEY)
      transaction.oncomplete = () => resolve()
      transaction.onerror = () => reject(transaction.error ?? new Error('Could not keep the push target'))
    })
  } finally {
    db.close()
  }
}

/** The message to open, read once: it is removed in the same step so a reload doesn't open it again. */
export async function takePushTarget(): Promise<PushTarget | null> {
  const db = await openDatabase()
  try {
    return await new Promise<PushTarget | null>((resolve, reject) => {
      const transaction = db.transaction(STORE, 'readwrite')
      const store = transaction.objectStore(STORE)
      const read = store.get(KEY)
      let found: PushTarget | null = null
      read.onsuccess = () => {
        found = isPushTarget(read.result) ? read.result : null
        store.delete(KEY)
      }
      transaction.oncomplete = () => resolve(found)
      transaction.onerror = () => reject(transaction.error ?? new Error('Could not read the push target'))
    })
  } finally {
    db.close()
  }
}
