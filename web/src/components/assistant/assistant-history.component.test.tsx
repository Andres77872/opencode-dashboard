import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { AssistantHistory } from './assistant-history'
import type { AssistantSessions } from './use-assistant-sessions'
import type { AssistantChatSessionSummary } from '../../types/assistant'

const DAY = 86_400_000

function summary(id: string, title: string, updatedMs: number, extra: Partial<AssistantChatSessionSummary> = {}): AssistantChatSessionSummary {
  return { id, title, created_ms: updatedMs, updated_ms: updatedMs, message_count: 2, turn_count: 1, model: 'kimi-k2', provider: 'kimi', ...extra }
}

function sessions(): AssistantChatSessionSummary[] {
  const now = Date.now()
  return [
    summary('cs_a', 'Weekly token report', now),
    summary('cs_b', 'Tool failures', now, { model: 'MiniMax-M3', provider: 'minimax', turn_count: 3 }),
    summary('cs_c', 'Old cost audit', now - 40 * DAY),
  ]
}

function store(overrides: Partial<AssistantSessions> = {}): AssistantSessions {
  return {
    sessions: sessions(),
    loading: false,
    loaded: true,
    error: null,
    busyIds: new Set<string>(),
    clearing: false,
    refresh: vi.fn(),
    rename: vi.fn(async () => null),
    remove: vi.fn(async () => true),
    clearAll: vi.fn(async () => true),
    ...overrides,
  }
}

function renderHistory(overrides: Partial<AssistantSessions> = {}, activeSessionId: string | null = 'cs_a') {
  const value = store(overrides)
  const onSelect = vi.fn()
  const onClose = vi.fn()
  render(
    <AssistantHistory store={value} activeSessionId={activeSessionId} opening={false} openError={null} onSelect={onSelect} onClose={onClose} />,
  )
  return { store: value, onSelect, onClose }
}

describe('AssistantHistory', () => {
  it('groups conversations by when they were last used and marks the open one', () => {
    renderHistory()

    const today = within(screen.getByRole('region', { name: 'Today' }))
    expect(today.getByText('Weekly token report')).toBeTruthy()
    expect(today.getByText('Tool failures')).toBeTruthy()
    expect(within(screen.getByRole('region', { name: 'Older' })).getByText('Old cost audit')).toBeTruthy()

    const open = today.getByRole('button', { name: /^Weekly token report/ })
    expect(open.getAttribute('aria-current')).toBe('true')
    expect(within(open).getByText('Open')).toBeTruthy()
    expect(today.getByRole('button', { name: /^Tool failures/ }).getAttribute('aria-current')).toBeNull()
    expect(screen.getByText('3 conversations, stored on this machine')).toBeTruthy()
  })

  it('searches by name and model, and says so when nothing matches', () => {
    renderHistory()
    const search = screen.getByLabelText('Search saved conversations')

    fireEvent.change(search, { target: { value: 'minimax' } })
    expect(screen.queryByText('Weekly token report')).toBeNull()
    expect(screen.getByText('Tool failures')).toBeTruthy()
    expect(screen.getByText('1 of 3 shown')).toBeTruthy()

    fireEvent.change(search, { target: { value: 'nothing like this' } })
    expect(screen.getByText(/No conversation matches “nothing like this”/)).toBeTruthy()

    fireEvent.click(screen.getByRole('button', { name: 'Clear the search' }))
    expect(screen.getByText('Weekly token report')).toBeTruthy()
    expect(screen.getByText('Old cost audit')).toBeTruthy()
  })

  it('opens a conversation and goes back to the chat', () => {
    const { onSelect, onClose } = renderHistory()
    fireEvent.click(screen.getByRole('button', { name: /^Tool failures/ }))
    expect(onSelect).toHaveBeenCalledWith('cs_b')
    fireEvent.click(screen.getByRole('button', { name: 'Back to chat' }))
    expect(onClose).toHaveBeenCalled()
  })

  it('renames in place with the title the server would store', async () => {
    const { store: value } = renderHistory()
    fireEvent.click(screen.getByRole('button', { name: 'Rename conversation Tool failures' }))

    const input = screen.getByLabelText('Conversation name') as HTMLInputElement
    expect(input.value).toBe('Tool failures')
    fireEvent.change(input, { target: { value: '  Failing   tools\tthis week ' } })
    fireEvent.submit(input.closest('form') as HTMLFormElement)

    await waitFor(() => expect(value.rename).toHaveBeenCalledWith('cs_b', 'Failing tools this week'))
    // Stored: the field closes, the row is back and it holds focus. Focus moves
    // in an effect, which can run after the DOM change waitFor just saw.
    await waitFor(() => expect(screen.queryByLabelText('Conversation name')).toBeNull())
    await waitFor(() => expect(document.activeElement).toBe(screen.getByRole('button', { name: /^Tool failures/ })))
  })

  it('keeps the rename field open with the reason when the server refuses', async () => {
    const rename = vi.fn(async () => 'The conversation could not be renamed.')
    renderHistory({ rename })
    fireEvent.click(screen.getByRole('button', { name: 'Rename conversation Tool failures' }))
    const input = screen.getByLabelText('Conversation name')

    // A blank name never reaches the server.
    fireEvent.change(input, { target: { value: '   ' } })
    fireEvent.submit(input.closest('form') as HTMLFormElement)
    expect(await screen.findByText('Give the conversation a name.')).toBeTruthy()
    expect(rename).not.toHaveBeenCalled()

    fireEvent.change(input, { target: { value: 'Another name' } })
    fireEvent.submit(input.closest('form') as HTMLFormElement)
    expect(await screen.findByText('The conversation could not be renamed.')).toBeTruthy()
    expect(screen.getByLabelText('Conversation name')).toBeTruthy()

    // Escape abandons the edit.
    fireEvent.keyDown(screen.getByLabelText('Conversation name'), { key: 'Escape' })
    expect(screen.queryByLabelText('Conversation name')).toBeNull()
    expect(screen.getByText('Tool failures')).toBeTruthy()
    await waitFor(() => expect(document.activeElement).toBe(screen.getByRole('button', { name: /^Tool failures/ })))
  })

  it('asks before deleting one conversation', async () => {
    const { store: value } = renderHistory()
    fireEvent.click(screen.getByRole('button', { name: 'Delete conversation Tool failures' }))

    const dialog = within(await screen.findByRole('alertdialog'))
    expect(dialog.getByText(/“Tool failures” and its saved answers are removed/)).toBeTruthy()
    fireEvent.click(dialog.getByRole('button', { name: 'Cancel' }))
    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull())
    expect(value.remove).not.toHaveBeenCalled()

    fireEvent.click(screen.getByRole('button', { name: 'Delete conversation Tool failures' }))
    fireEvent.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Delete' }))
    expect(value.remove).toHaveBeenCalledWith('cs_b')

    // The deleted row's button cannot take focus back, so the next row does.
    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull())
    await waitFor(() => expect(document.activeElement).toBe(screen.getByRole('button', { name: /^Old cost audit/ })))
  })

  it('leaves focus with the row when its delete fails', async () => {
    const { store: value } = renderHistory({ remove: vi.fn(async () => false) })
    const trigger = screen.getByRole('button', { name: 'Delete conversation Tool failures' })
    trigger.focus()
    fireEvent.click(trigger)
    fireEvent.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Delete' }))
    expect(value.remove).toHaveBeenCalledWith('cs_b')

    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull())
    await waitFor(() => expect(document.activeElement).toBe(trigger))
  })

  it('asks before deleting everything, naming how many', async () => {
    const { store: value } = renderHistory()
    fireEvent.click(screen.getByRole('button', { name: 'Delete all' }))

    const dialog = within(await screen.findByRole('alertdialog'))
    expect(dialog.getByText('Delete all 3 saved conversations?')).toBeTruthy()
    expect(value.clearAll).not.toHaveBeenCalled()
    fireEvent.click(dialog.getByRole('button', { name: 'Delete all' }))
    expect(value.clearAll).toHaveBeenCalledTimes(1)

    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull())
    await waitFor(() => expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Back to chat' })))
  })

  it('explains an empty history and reports a failed load above the list', () => {
    const { store: value } = renderHistory({ sessions: [], error: null })
    expect(screen.getByText('No saved conversations yet')).toBeTruthy()
    expect(screen.queryByLabelText('Search saved conversations')).toBeNull()
    expect(screen.queryByRole('button', { name: 'Delete all' })).toBeNull()
    expect(value.refresh).not.toHaveBeenCalled()
  })

  it('offers a retry when the list could not be loaded, without hiding what it has', () => {
    const { store: value } = renderHistory({ error: 'Saved conversations are unavailable.' })
    const alert = within(screen.getByRole('alert'))
    expect(alert.getByText('Saved conversations are unavailable.')).toBeTruthy()
    expect(screen.getByText('Weekly token report')).toBeTruthy()
    fireEvent.click(alert.getByRole('button', { name: 'Try again' }))
    expect(value.refresh).toHaveBeenCalledTimes(1)
  })
})
