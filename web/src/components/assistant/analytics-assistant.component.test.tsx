import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { MemoryRouter, useLocation } from 'react-router-dom'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { AnalyticsAssistant } from './analytics-assistant'
import { DashboardContext, type DashboardContextValue } from '../layout/dashboard-context'
import { ASSISTANT_LAUNCHER_SLOT_ID } from '../../lib/assistant-launcher'
import { ASSISTANT_PREFERENCES_KEY, type AssistantPreferences } from '../../lib/assistant-position'
import { resetAssistantProvidersStore } from '../../lib/assistant-providers-store'
import type {
  AssistantChatSessionDetail,
  AssistantChatSessionSummary,
  AssistantProvidersResponse,
  AssistantStatusResponse,
} from '../../types/assistant'

const SESSION_ID = 'cs_0123456789abcdef0123456789abcdef'

const STATUS: AssistantStatusResponse = {
  available: true,
  provider: 'custom_local',
  model: 'local-model',
  privacy_notice: 'Requests go to the endpoint you configured.',
  consent_version: 'consent-test',
  consent_token: 'token-test',
  capabilities: ['get_overview'],
  specialists: [],
  sessions_persisted: true,
  selection_revision: 3,
  verified: true,
  destination_label: 'http://127.0.0.1:8080',
}

const PROVIDERS: AssistantProvidersResponse = {
  selection: { provider_id: 'custom_local', model_id: 'local-model', revision: 3, updated_ms: 1 },
  providers: [{
    id: 'custom_local', kind: 'custom', name: 'Local model', built_in: false,
    base_url: 'http://127.0.0.1:8080/v1', destination_label: 'http://127.0.0.1:8080',
    available: true, api_key_configured: true, insecure_transport_ack: true, catalog: { status: 'ready' },
    models: [{ id: 'local-model', context_limit: 32768, verified: true, selectable: true }],
  }],
}

const SAVED: AssistantChatSessionSummary = {
  id: SESSION_ID, title: 'Weekly token report', provider: 'custom_local', model: 'local-model',
  created_ms: Date.now(), updated_ms: Date.now(), message_count: 2, turn_count: 1,
}

const DETAIL: AssistantChatSessionDetail = {
  session: SAVED,
  messages: [
    { id: 1, role: 'user', content: 'How many tokens this week?', created_ms: 1 },
    { id: 2, role: 'assistant', content: 'You used 2.5B tokens.', signature: 'signed', provider: 'custom_local', model: 'local-model', created_ms: 2 },
  ],
}

function json(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
}

/** A chat stream the test feeds one NDJSON event at a time. */
function controllableStream() {
  let controller!: ReadableStreamDefaultController<Uint8Array>
  const body = new ReadableStream<Uint8Array>({ start: (value) => { controller = value } })
  const encoder = new TextEncoder()
  return {
    response: new Response(body, { status: 200, headers: { 'Content-Type': 'application/x-ndjson' } }),
    send: (event: object) => controller.enqueue(encoder.encode(`${JSON.stringify(event)}\n`)),
    end: () => controller.close(),
  }
}

interface Api {
  status?: AssistantStatusResponse
  chat?: () => Response
  session?: () => Response
}

function stubApi(api: Api = {}) {
  const requests: Array<{ path: string; method: string; body: string; signal?: AbortSignal | null }> = []
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const path = String(input)
    const method = init?.method ?? 'GET'
    requests.push({ path, method, body: String(init?.body ?? ''), signal: init?.signal })
    if (path.endsWith('/assistant/status')) return json(api.status ?? STATUS)
    if (path.endsWith('/assistant/providers')) return json(PROVIDERS)
    if (path.endsWith('/assistant/chat/stream')) return api.chat?.() ?? json({ message: 'no chat stub' }, 500)
    if (path.endsWith('/assistant/sessions')) return json({ sessions: [SAVED] })
    if (path.includes('/assistant/sessions/')) return api.session?.() ?? json(DETAIL)
    return json({ message: `unexpected ${method} ${path}` }, 404)
  }))
  return requests
}

function storePreferences(preferences: Partial<AssistantPreferences>) {
  localStorage.setItem(ASSISTANT_PREFERENCES_KEY, JSON.stringify(preferences))
}

function storedPreferences(): Partial<AssistantPreferences> {
  return JSON.parse(localStorage.getItem(ASSISTANT_PREFERENCES_KEY) ?? '{}') as Partial<AssistantPreferences>
}

const ACCEPTED: Partial<AssistantPreferences> = {
  privacyAcceptedVersion: STATUS.consent_version,
  privacyAcceptedConsentToken: STATUS.consent_token,
}

const DASHBOARD = {
  selectedSourceId: 'opencode',
  selectedSourceInfo: { id: 'opencode', label: 'OpenCode' },
} as unknown as DashboardContextValue

/** Shows where the router is, so a test can see a navigation happen. */
function LocationProbe() {
  const location = useLocation()
  return <output data-testid="location">{`${location.pathname}${location.hash}`}</output>
}

function renderAssistant(path = '/daily') {
  return render(
    <MemoryRouter initialEntries={[path]}>
      <DashboardContext.Provider value={DASHBOARD}>
        <header>
          <span id={ASSISTANT_LAUNCHER_SLOT_ID} data-testid="launcher-slot" />
        </header>
        <AnalyticsAssistant />
        <LocationProbe />
      </DashboardContext.Provider>
    </MemoryRouter>,
  )
}

const launcher = () => within(screen.getByTestId('launcher-slot')).getByRole('button')

describe('AnalyticsAssistant', () => {
  beforeEach(() => {
    localStorage.clear()
  })

  afterEach(() => {
    vi.unstubAllGlobals()
    resetAssistantProvidersStore()
    document.documentElement.style.removeProperty('--assistant-dock-width')
  })

  it('puts its launcher in the top bar and shows what is sent before the first question', async () => {
    stubApi()
    renderAssistant()

    await waitFor(() => expect(launcher().getAttribute('aria-label')).toBe('Open the analytics assistant'))
    expect(launcher().getAttribute('aria-expanded')).toBe('false')
    expect(screen.queryByRole('dialog')).toBeNull()

    fireEvent.click(launcher())
    const panel = within(await screen.findByRole('dialog'))
    expect(panel.getByText('Before you start')).toBeTruthy()
    // Where questions go is stated before anything can be asked.
    expect(panel.getByText('http://127.0.0.1:8080')).toBeTruthy()
    expect(panel.getByText('Local model · local-model')).toBeTruthy()
    expect(panel.getByText('Coding transcripts and prompts.')).toBeTruthy()
    expect(panel.queryByRole('textbox')).toBeNull()

    fireEvent.click(panel.getByRole('button', { name: 'Agree and continue' }))
    expect(await panel.findByRole('textbox', { name: 'Ask about usage analytics' })).toBeTruthy()
    // What a question will be about is shown next to where it is typed.
    expect(panel.getAllByText('Daily usage · OpenCode · Last 7 days').length).toBeGreaterThan(0)
    await waitFor(() => expect(storedPreferences()).toMatchObject({ open: true, ...ACCEPTED }))
  })

  it('declining the disclosure closes the panel without recording consent', async () => {
    stubApi()
    renderAssistant()
    await waitFor(() => expect(launcher().getAttribute('aria-label')).toBe('Open the analytics assistant'))
    fireEvent.click(launcher())
    fireEvent.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Not now' }))

    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    await waitFor(() => expect(storedPreferences().open).toBe(false))
    expect(storedPreferences().privacyAcceptedVersion ?? null).toBeNull()
  })

  it('offers setup instead of a chat when no model is selected', async () => {
    stubApi({ status: { ...STATUS, available: false, provider: '', model: '', reason: 'no assistant model is selected' } })
    storePreferences({ open: true, ...ACCEPTED })
    renderAssistant()

    await waitFor(() => expect(launcher().getAttribute('aria-label')).toBe('Set up the analytics assistant'))
    expect(launcher().textContent).toContain('Set up assistant')
    // Stored as open, but there is nothing to open.
    expect(screen.queryByRole('dialog')).toBeNull()
  })

  it('comes back to the conversation that was open before a reload', async () => {
    const requests = stubApi()
    storePreferences({ open: true, sessionId: SESSION_ID, ...ACCEPTED })
    renderAssistant()

    const panel = within(await screen.findByRole('dialog'))
    expect(await panel.findByText('You used 2.5B tokens.')).toBeTruthy()
    expect(panel.getByText('How many tokens this week?')).toBeTruthy()
    expect(panel.getByText('Weekly token report')).toBeTruthy()
    expect(requests.filter((request) => request.path.endsWith(`/assistant/sessions/${SESSION_ID}`))).toHaveLength(1)
  })

  it('forgets a restored conversation that no longer exists', async () => {
    stubApi({ session: () => json({ message: 'assistant chat session not found' }, 404) })
    storePreferences({ open: true, sessionId: SESSION_ID, ...ACCEPTED })
    renderAssistant()

    const panel = within(await screen.findByRole('dialog'))
    expect(await panel.findByText('Ask about your agent usage')).toBeTruthy()
    await waitFor(() => expect(storedPreferences().sessionId ?? null).toBeNull())
  })

  it('keeps answering while the panel is closed and says when the answer is ready', async () => {
    const stream = controllableStream()
    const requests = stubApi({ chat: () => stream.response })
    storePreferences({ open: true, ...ACCEPTED })
    renderAssistant()

    const panel = within(await screen.findByRole('dialog'))
    const input = await panel.findByRole('textbox', { name: 'Ask about usage analytics' })
    fireEvent.change(input, { target: { value: 'Summarize my week' } })
    fireEvent.keyDown(input, { key: 'Enter' })

    // One control: it sends, and while an answer is on its way it stops.
    expect(await panel.findByRole('button', { name: 'Stop the answer' })).toBeTruthy()
    expect(panel.queryByRole('button', { name: 'Send question' })).toBeNull()
    expect(panel.getByText('Summarize my week')).toBeTruthy()
    stream.send({ type: 'start', model: 'local-model', provider: 'custom_local' })

    fireEvent.click(panel.getByRole('button', { name: 'Close the assistant' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    await waitFor(() => expect(launcher().textContent).toContain('Analyzing…'))
    // Closing put the panel away; it did not cancel the request.
    const chat = requests.find((request) => request.path.endsWith('/assistant/chat/stream'))
    expect(chat?.signal?.aborted).toBe(false)
    expect(JSON.parse(chat?.body ?? '{}')).toMatchObject({
      messages: [{ role: 'user', content: 'Summarize my week' }],
      context: { route: '/daily', source: 'opencode', period: '7d' },
      consent_version: STATUS.consent_version,
      selection_revision: STATUS.selection_revision,
    })

    stream.send({ type: 'content_delta', delta: 'Steady ' })
    stream.send({
      type: 'complete',
      message: { role: 'assistant', content: 'Steady week.', signature: 'signed' },
      model: 'local-model',
      provider: 'custom_local',
      tools_used: [],
      tool_calls: [],
      subagents: [],
      session_id: SESSION_ID,
      session_title: 'Summarize my week',
    })
    stream.end()

    await waitFor(() => expect(launcher().textContent).toContain('Answer ready'))
    fireEvent.click(launcher())
    const reopened = within(await screen.findByRole('dialog'))
    expect(await reopened.findByText('Steady week.')).toBeTruthy()
    expect(launcher().textContent).not.toContain('Answer ready')
    // The saved conversation is remembered for the next reload.
    await waitFor(() => expect(storedPreferences().sessionId).toBe(SESSION_ID))
  })

  it('keeps a failed turn in the transcript with its reason and a retry', async () => {
    let attempt = 0
    const requests = stubApi({
      chat: () => {
        attempt += 1
        if (attempt === 1) return json({ message: 'the provider is busy; try again shortly' }, 429)
        const stream = controllableStream()
        stream.send({ type: 'start', model: 'local-model' })
        stream.send({
          type: 'complete',
          message: { role: 'assistant', content: 'Second try worked.', signature: 'signed' },
          model: 'local-model', tools_used: [], tool_calls: [], subagents: [],
        })
        stream.end()
        return stream.response
      },
    })
    storePreferences({ open: true, ...ACCEPTED })
    renderAssistant()

    const panel = within(await screen.findByRole('dialog'))
    const input = await panel.findByRole('textbox', { name: 'Ask about usage analytics' }) as HTMLTextAreaElement
    fireEvent.change(input, { target: { value: 'Which tools fail?' } })
    fireEvent.keyDown(input, { key: 'Enter' })

    const alert = within(await panel.findByRole('alert'))
    expect(alert.getByText('This answer did not complete')).toBeTruthy()
    expect(alert.getByText('The provider is busy; try again shortly.')).toBeTruthy()
    // The question stays where it was asked, and the composer is left free.
    expect(panel.getByText('Which tools fail?')).toBeTruthy()
    expect(input.value).toBe('')

    fireEvent.click(alert.getByRole('button', { name: 'Retry' }))
    expect(await panel.findByText('Second try worked.')).toBeTruthy()
    expect(panel.queryByRole('alert')).toBeNull()
    expect(panel.getAllByText('Which tools fail?')).toHaveLength(1)
    // The failed turn is not replayed to the model: one question, sent twice.
    const chats = requests.filter((request) => request.path.endsWith('/assistant/chat/stream'))
    expect(chats).toHaveLength(2)
    expect(JSON.parse(chats[1].body).messages).toEqual([{ role: 'user', content: 'Which tools fail?' }])
  })

  it('names a rejected API key and leads to where it is replaced', async () => {
    stubApi({
      chat: () => {
        const stream = controllableStream()
        stream.send({ type: 'start', model: 'local-model' })
        stream.send({
          type: 'error',
          message: 'the provider rejected the saved API key (HTTP 401); replace it in the provider settings, then retry',
          reason: 'authentication',
        })
        stream.end()
        return stream.response
      },
    })
    storePreferences({ open: true, ...ACCEPTED })
    renderAssistant()

    const panel = within(await screen.findByRole('dialog'))
    const input = await panel.findByRole('textbox', { name: 'Ask about usage analytics' })
    fireEvent.change(input, { target: { value: 'Which tools fail?' } })
    fireEvent.keyDown(input, { key: 'Enter' })

    const alert = within(await panel.findByRole('alert'))
    expect(alert.getByText(/rejected the saved API key \(HTTP 401\)/)).toBeTruthy()
    // Asking again cannot fix a key; the fix comes first, the retry stays for after.
    const buttons = alert.getAllByRole('button').map((button) => button.textContent)
    expect(buttons).toEqual(['Update API key', 'Retry'])

    fireEvent.click(alert.getByRole('button', { name: 'Update API key' }))
    expect(screen.getByTestId('location').textContent).toBe('/config#assistant-providers')
  })

  it('offers no settings shortcut for a failure that retrying can fix', async () => {
    stubApi({ chat: () => json({ message: 'assistant is busy; try again shortly', reason: 'busy' }, 429) })
    storePreferences({ open: true, ...ACCEPTED })
    renderAssistant()

    const panel = within(await screen.findByRole('dialog'))
    const input = await panel.findByRole('textbox', { name: 'Ask about usage analytics' })
    fireEvent.change(input, { target: { value: 'Which tools fail?' } })
    fireEvent.keyDown(input, { key: 'Enter' })

    const alert = within(await panel.findByRole('alert'))
    expect(alert.getAllByRole('button').map((button) => button.textContent)).toEqual(['Retry'])
  })

  it('lists saved conversations and opens one from the list', async () => {
    stubApi()
    storePreferences({ open: true, ...ACCEPTED })
    renderAssistant()

    const panel = within(await screen.findByRole('dialog'))
    fireEvent.click(await panel.findByRole('button', { name: 'Saved conversations' }))
    const history = within(await panel.findByRole('region', { name: 'Saved conversations' }))
    fireEvent.click(await history.findByRole('button', { name: /^Weekly token report/ }))

    expect(await panel.findByText('You used 2.5B tokens.')).toBeTruthy()
    expect(panel.queryByRole('region', { name: 'Saved conversations' })).toBeNull()
    await waitFor(() => expect(storedPreferences().sessionId).toBe(SESSION_ID))
    // The row that was clicked is gone; the keyboard continues in the composer.
    await waitFor(() => expect(document.activeElement).toBe(panel.getByRole('textbox')))

    // Going back from the list hands focus to the composer the same way.
    fireEvent.click(panel.getByRole('button', { name: 'Saved conversations' }))
    const again = within(await panel.findByRole('region', { name: 'Saved conversations' }))
    const back = again.getByRole('button', { name: 'Back to chat' })
    back.focus()
    fireEvent.click(back)
    await waitFor(() => expect(document.activeElement).toBe(panel.getByRole('textbox')))

    // A new chat starts clean and is no longer tied to the saved conversation.
    fireEvent.click(panel.getByRole('button', { name: 'New chat' }))
    expect(await panel.findByText('Ask about your agent usage')).toBeTruthy()
    await waitFor(() => expect(storedPreferences().sessionId ?? null).toBeNull())
  })
})
