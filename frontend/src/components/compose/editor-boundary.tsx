/**
 * Keeps a failed editor load from blanking the app. The editor is a separate file: a tab left
 * open across an update asks for one that no longer exists, and offline it can't be fetched.
 * Nothing reloads by itself, since another compose may hold unsaved text.
 */
import { Component, type ErrorInfo, type ReactNode } from 'react'
import { Button } from '@eigenpost/ui/components/button'
import { Notice } from '@eigenpost/ui/components/notice'
import { useT } from '@/i18n'

interface EditorBoundaryProps {
  children: ReactNode
}

export class EditorBoundary extends Component<EditorBoundaryProps, { failed: boolean }> {
  state = { failed: false }

  static getDerivedStateFromError() {
    return { failed: true }
  }

  componentDidCatch(error: Error, info: ErrorInfo) {
    console.warn('Loading the editor failed', error, info.componentStack)
  }

  render() {
    if (!this.state.failed) return this.props.children
    return <EditorFailed />
  }
}

/** A function component, so the words follow the language (the boundary is a class). */
function EditorFailed() {
  const t = useT()
  return (
    <Notice
      tone="danger"
      action={
        <Button type="button" variant="outline" size="sm" onClick={() => window.location.reload()}>
          {t('compose.editor.reload')}
        </Button>
      }
    >
      {t('compose.editor.notLoaded')}
    </Notice>
  )
}
