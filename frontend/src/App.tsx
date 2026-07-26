import { useState } from 'react'
import { ComposeButton } from '@/components/compose-button'
import { FiltersButton } from '@/components/filters-button'
import { FolderList } from '@/components/folder-list'
import { MessageList } from '@/components/message-list'
import { MessageView } from '@/components/message-view'

// Single hardcoded account, matching the backend's IMAPIO_DEFAULT_ACCOUNT_ID stopgap
// (backend/cmd/server/main.go) — no login/multi-account UI, per plan.md's Frontend
// Slice amendment Scale/Scope note.
const ACCOUNT_ID = 'test'

function App() {
  const [selectedFolder, setSelectedFolder] = useState<string | null>(null)
  const [selectedUid, setSelectedUid] = useState<number | null>(null)

  function handleSelectFolder(folderName: string) {
    setSelectedFolder(folderName)
    setSelectedUid(null)
  }

  return (
    <div className="flex h-svh flex-col">
      <header className="flex items-center justify-between border-b px-4 py-3">
        <h1 className="text-lg font-semibold">Imapio</h1>
        <div className="flex items-center gap-2">
          <FiltersButton accountId={ACCOUNT_ID} />
          <ComposeButton accountId={ACCOUNT_ID} />
        </div>
      </header>
      <div className="grid min-h-0 flex-1 grid-cols-[16rem_20rem_1fr]">
        <aside className="min-h-0 overflow-y-auto border-r">
          <FolderList
            accountId={ACCOUNT_ID}
            selectedFolder={selectedFolder}
            onSelectFolder={handleSelectFolder}
          />
        </aside>
        <section className="min-h-0 overflow-y-auto border-r">
          <MessageList
            accountId={ACCOUNT_ID}
            folder={selectedFolder}
            selectedUid={selectedUid}
            onSelectMessage={setSelectedUid}
          />
        </section>
        <main className="flex min-h-0 flex-col">
          <MessageView accountId={ACCOUNT_ID} folder={selectedFolder} uid={selectedUid} />
        </main>
      </div>
    </div>
  )
}

export default App
