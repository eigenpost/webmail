import { render, screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import { MessageView } from '@/components/message-view'

describe('MessageView', () => {
  it('renders a placeholder when uid is null', () => {
    render(<MessageView accountId="test" folder="INBOX" uid={null} />)

    expect(screen.getByText(/select a message to view/i)).toBeInTheDocument()
    expect(screen.queryByTitle('Message body')).not.toBeInTheDocument()
  })

  it('renders a placeholder when folder is null', () => {
    render(<MessageView accountId="test" folder={null} uid={42} />)

    expect(screen.getByText(/select a message to view/i)).toBeInTheDocument()
  })

  it('renders an iframe pointed at the streaming body-part URL for the given uid', () => {
    render(<MessageView accountId="test" folder="INBOX" uid={42} />)

    const iframe = screen.getByTitle('Message body')
    expect(iframe).toBeInTheDocument()
    expect(iframe.getAttribute('src')).toBe(
      `${import.meta.env.VITE_API_BASE_URL}/api/v1/accounts/test/folders/INBOX/messages/42/parts/-`,
    )
    expect(iframe).toHaveAttribute('sandbox', 'allow-same-origin')
  })

  it('percent-encodes the folder name in the src URL', () => {
    render(<MessageView accountId="test" folder="Sub Folder" uid={7} />)

    const iframe = screen.getByTitle('Message body')
    expect(iframe.getAttribute('src')).toContain('Sub%20Folder')
  })
})
