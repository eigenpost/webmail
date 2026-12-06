import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { FilterRuleDialog, type FilterRuleDialogProps } from '@/components/filter-rule-dialog'
import { ApiError } from '@/lib/api'
import type { Action, Condition, FilterExtensions, Folder, Rule } from '@eigenpost/api/types'
import type { UseFoldersResult } from '@/hooks/use-folders'

vi.mock('@/hooks/use-folders', () => ({
  useFolders: vi.fn(),
}))

import { useFolders } from '@/hooks/use-folders'

function folder(name: string): Folder {
  return { name, delimiter: '/', attributes: [], uidValidity: 1, exists: 0, unseen: 0, uidNext: 0 }
}

const all: FilterExtensions = { mailbox: true, imap4flags: true, copy: true }

const existing: Rule = {
  id: 'r1',
  name: 'News',
  on: true,
  match: 'all',
  conditions: [{ field: 'from', op: 'contains', value: 'news@example.com' }],
  actions: [{ type: 'read' }],
}

function renderDialog(props: Partial<FilterRuleDialogProps> = {}) {
  const onSave = props.onSave ?? vi.fn().mockResolvedValue(undefined)
  const onOpenChange = props.onOpenChange ?? vi.fn()
  render(
    <FilterRuleDialog accountId="test" extensions={all} open {...props} onSave={onSave} onOpenChange={onOpenChange} />,
  )
  return { onSave, onOpenChange, dialog: screen.getByRole('dialog') }
}

const conditionValues = () => screen.queryAllByRole('textbox', { name: 'Value' })
const actionSelects = () => screen.queryAllByRole('combobox', { name: 'Action' })

describe('FilterRuleDialog', () => {
  beforeEach(() => {
    vi.mocked(useFolders).mockReturnValue({ data: [folder('INBOX'), folder('News')] } as UseFoldersResult)
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  describe('the title', () => {
    it('is New filter without a rule', () => {
      renderDialog()
      expect(screen.getByRole('dialog', { name: 'New filter' })).toBeInTheDocument()
    })

    it('is Edit filter for a rule', () => {
      renderDialog({ initial: existing })
      expect(screen.getByRole('dialog', { name: 'Edit filter' })).toBeInTheDocument()
      expect(screen.getByRole('textbox', { name: 'Name' })).toHaveValue('News')
      expect(conditionValues()[0]).toHaveValue('news@example.com')
    })

    it('is New filter for a filled-in rule marked new', () => {
      renderDialog({ initial: existing, isNew: true })
      expect(screen.getByRole('dialog', { name: 'New filter' })).toBeInTheDocument()
    })
  })

  describe('rows', () => {
    it('adds and removes conditions, always keeping one', async () => {
      const user = userEvent.setup()
      renderDialog()

      expect(conditionValues()).toHaveLength(1)
      expect(screen.getByRole('button', { name: 'Remove condition' })).toBeDisabled()
      // One condition has no match choice.
      expect(screen.queryByText('All conditions')).not.toBeInTheDocument()

      await user.click(screen.getByRole('button', { name: 'Add condition' }))
      expect(conditionValues()).toHaveLength(2)
      expect(screen.getByText('All conditions')).toBeInTheDocument()
      const removes = screen.getAllByRole('button', { name: 'Remove condition' })
      removes.forEach((button) => expect(button).toBeEnabled())

      await user.type(conditionValues()[1], 'second')
      await user.click(removes[0])
      expect(conditionValues()).toHaveLength(1)
      expect(conditionValues()[0]).toHaveValue('second')
    })

    it('adds an action of the first type it can take, and removes it', async () => {
      const user = userEvent.setup()
      renderDialog()

      expect(actionSelects()).toHaveLength(0)
      await user.click(screen.getByRole('button', { name: 'Add action' }))
      expect(actionSelects()).toHaveLength(1)
      expect(actionSelects()[0]).toHaveTextContent('Move to folder')

      // Move is taken now, so the next row starts at the next type.
      await user.click(screen.getByRole('button', { name: 'Add action' }))
      expect(actionSelects()[1]).toHaveTextContent('Mark as read')

      await user.click(screen.getAllByRole('button', { name: 'Remove action' })[0])
      expect(actionSelects()).toHaveLength(1)
      expect(actionSelects()[0]).toHaveTextContent('Mark as read')
    })

    it('disables Add condition at 10 conditions', async () => {
      const user = userEvent.setup()
      const condition: Condition = { field: 'subject', op: 'contains', value: 'x' }
      renderDialog({ initial: { ...existing, conditions: Array.from({ length: 9 }, () => condition) } })

      const add = screen.getByRole('button', { name: 'Add condition' })
      expect(add).not.toHaveAttribute('aria-disabled')
      await user.click(add)
      expect(conditionValues()).toHaveLength(10)

      // The limit renders the button anew, disabled with the reason.
      const atLimit = screen.getByRole('button', { name: 'Add condition' })
      expect(atLimit).toHaveAttribute('aria-disabled', 'true')
      expect(atLimit).toHaveAccessibleDescription('At most 10 conditions')
      await user.click(atLimit)
      expect(conditionValues()).toHaveLength(10)
    })

    it('disables Add action at 6 actions', async () => {
      const user = userEvent.setup()
      const actions: Action[] = [
        { type: 'move', folder: 'News' },
        { type: 'read' },
        { type: 'flag' },
        { type: 'forward', address: 'alice@example.org' },
        { type: 'forward', address: 'bob@example.org' },
        { type: 'stop' },
      ]
      renderDialog({ initial: { ...existing, actions } })

      const add = screen.getByRole('button', { name: 'Add action' })
      expect(add).toHaveAttribute('aria-disabled', 'true')
      expect(add).toHaveAccessibleDescription('At most 6 actions')
      await user.click(add)
      expect(actionSelects()).toHaveLength(6)
    })

    it('shows actions the server lacks disabled, with the reason', async () => {
      const user = userEvent.setup()
      renderDialog({ initial: { ...existing, actions: [{ type: 'stop' }] }, extensions: { ...all, imap4flags: false } })

      await user.click(actionSelects()[0])
      const read = await screen.findByRole('option', { name: /Mark as read/ })
      const flag = screen.getByRole('option', { name: /^Flag/ })
      for (const option of [read, flag]) {
        expect(option).toHaveAttribute('aria-disabled', 'true')
        expect(option).toHaveTextContent('Not offered by this mail server')
      }
      expect(screen.getByRole('option', { name: 'Move to folder' })).not.toHaveAttribute('aria-disabled', 'true')
    })
  })

  describe('saving', () => {
    it('shows mistakes only from the first Save on, then follows the typing', async () => {
      const user = userEvent.setup()
      const { onSave } = renderDialog()

      expect(screen.queryByText('Enter a value')).not.toBeInTheDocument()
      expect(screen.queryByText('Add an action')).not.toBeInTheDocument()

      await user.click(screen.getByRole('button', { name: 'Save' }))

      expect(await screen.findByText('Enter a value')).toBeInTheDocument()
      expect(screen.getByText('Add an action')).toBeInTheDocument()
      expect(conditionValues()[0]).toHaveAttribute('aria-invalid', 'true')
      expect(onSave).not.toHaveBeenCalled()

      await user.type(conditionValues()[0], 'a@example.com')
      expect(screen.queryByText('Enter a value')).not.toBeInTheDocument()
      expect(conditionValues()[0]).toHaveAttribute('aria-invalid', 'false')
    })

    it('shows a bad forward address next to it', async () => {
      const user = userEvent.setup()
      const { onSave } = renderDialog({ initial: { ...existing, actions: [{ type: 'forward', address: 'bob' }] } })

      await user.click(screen.getByRole('button', { name: 'Save' }))

      expect(await screen.findByText('Enter one valid address')).toBeInTheDocument()
      expect(screen.getByRole('textbox', { name: 'Address' })).toHaveAttribute('aria-invalid', 'true')
      expect(onSave).not.toHaveBeenCalled()
    })

    it('saves the rule trimmed and closes', async () => {
      const user = userEvent.setup()
      const { onSave, onOpenChange } = renderDialog({
        initial: {
          ...existing,
          name: '',
          conditions: [{ field: 'from', op: 'is', value: '  alice@example.com ' }],
          actions: [{ type: 'forward', address: ' bob@example.org ' }],
        },
      })

      await user.type(screen.getByRole('textbox', { name: 'Name' }), '  Alice  ')
      await user.click(screen.getByRole('button', { name: 'Save' }))

      await waitFor(() =>
        expect(onSave).toHaveBeenCalledWith({
          ...existing,
          name: 'Alice',
          conditions: [{ field: 'from', op: 'is', value: 'alice@example.com' }],
          actions: [{ type: 'forward', address: 'bob@example.org' }],
        }),
      )
      await waitFor(() => expect(onOpenChange).toHaveBeenCalledWith(false))
    })

    it("stays open with the server's message when the save fails", async () => {
      const user = userEvent.setup()
      const onSave = vi.fn().mockRejectedValue(new ApiError({ status: 422, code: 'script_rejected', message: 'bad script' }))
      const { onOpenChange, dialog } = renderDialog({ initial: existing, onSave })

      await user.click(within(dialog).getByRole('button', { name: 'Save' }))

      expect(await within(dialog).findByText('bad script')).toBeInTheDocument()
      expect(onOpenChange).not.toHaveBeenCalledWith(false)
    })
  })
})
