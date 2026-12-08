import { useCallback, useEffect, useRef, useState } from 'react'
import { ApiClientError, getAssistantSession, streamAssistantChat } from '../../lib/api'
import { AssistantStreamRemoteError } from '../../lib/assistant-stream'
import { boundAssistantHistory, dropAbandonedTurns } from '../../lib/assistant-history'
import {
  activitiesFromRecords,
  activitiesFromStoredMessage,
  applyStreamEvent,
  humanizeAgentName,
  settleActivities,
  type Activity,
} from '../../lib/assistant-activity'
import type {
  AssistantMessage,
  AssistantRequestContext,
  AssistantStatusResponse,
  AssistantStreamEvent,
  AssistantUsage,
} from '../../types/assistant'

export interface DisplayMessage extends AssistantMessage {
  id: number
  streaming?: boolean
  /**
   * Set when a turn ended without a complete, signed answer. Whatever streamed
   * in stays readable, but the turn is excluded from what is replayed to the
   * model.
   */
  stopped?: 'stopped' | 'failed'
  /** Why a failed turn ended. Shown with the turn it belongs to. */
  error?: string
  /** The server's failure class for a failed turn, such as "authentication". */
  errorReason?: string
  activities?: Activity[]
  usage?: AssistantUsage
  rounds?: number
  durationMs?: number
  provider?: string
  model?: string
}

export interface ConversationSession {
  id: string | null
  title: string | null
  usage?: AssistantUsage
}

export type LoadSessionResult = 'loaded' | 'missing' | 'failed' | 'aborted'

interface ConversationOptions {
  status: AssistantStatusResponse | null
  consentAccepted: boolean
  context: AssistantRequestContext
  /** Why the dashboard's current selection cannot be sent, or null. */
  blockedReason: string | null
  /** The selection changed under a request (HTTP 409): status and catalog are stale. */
  onSelectionConflict: () => void
  /** An answer finished; the panel may be closed when this fires. */
  onAnswerComplete: () => void
  /** The open conversation changed: saved under a new id, loaded, or cleared. */
  onSessionChange: (id: string | null) => void
}

const EMPTY_SESSION: ConversationSession = { id: null, title: null }

/**
 * The open conversation: its messages, the composer draft, and the one request
 * that may be in flight. Lives above the panel so closing the panel, docking
 * it, or opening the history never interrupts an answer.
 */
export function useAssistantConversation(options: ConversationOptions) {
  const { status, consentAccepted, context, blockedReason } = options
  const [messages, setMessages] = useState<DisplayMessage[]>([])
  const [draft, setDraft] = useState('')
  const [sending, setSending] = useState(false)
  const [liveMessage, setLiveMessage] = useState('')
  const [completedAnnouncement, setCompletedAnnouncement] = useState('')
  const [session, setSession] = useState<ConversationSession>(EMPTY_SESSION)
  const [loadingSession, setLoadingSession] = useState(false)

  // Stop and error recovery run from callbacks that must not be rebuilt on
  // every keystroke, but still need the latest draft, transcript and callbacks.
  const draftRef = useRef('')
  const messagesRef = useRef<DisplayMessage[]>([])
  const sessionRef = useRef<ConversationSession>(EMPTY_SESSION)
  const callbacksRef = useRef(options)
  useEffect(() => {
    draftRef.current = draft
    messagesRef.current = messages
    sessionRef.current = session
    callbacksRef.current = options
  })

  const abortRef = useRef<AbortController | null>(null)
  const loadAbortRef = useRef<AbortController | null>(null)
  const pendingRef = useRef<{ id: number; responseID: number; content: string } | null>(null)
  const requestIDRef = useRef(0)
  const messageIDRef = useRef(1)

  useEffect(() => () => {
    requestIDRef.current += 1
    abortRef.current?.abort()
    loadAbortRef.current?.abort()
  }, [])

  const applySession = useCallback((next: ConversationSession) => {
    const previousID = sessionRef.current.id
    sessionRef.current = next
    setSession(next)
    if (previousID !== next.id) callbacksRef.current.onSessionChange(next.id)
  }, [])

  /**
   * Ends the in-flight turn. Whatever streamed in is left on screen — an answer
   * cut short is still worth reading — and the composer is never overwritten,
   * because by now it may hold a follow-up typed during the response.
   */
  const stop = useCallback((announcement = 'Response stopped.') => {
    requestIDRef.current += 1
    abortRef.current?.abort()
    abortRef.current = null
    const pending = pendingRef.current
    pendingRef.current = null
    if (pending) {
      const partial = messagesRef.current.find((item) => item.id === pending.responseID)
      const produced = partial !== undefined
        && (partial.content.trim() !== '' || (partial.activities?.length ?? 0) > 0)
      if (!produced && !draftRef.current.trim()) {
        // Nothing came back and the composer is free: hand the question back
        // for editing instead of leaving an empty stopped turn behind.
        setMessages((current) => current.filter((item) => item.id !== pending.id && item.id !== pending.responseID))
        setDraft(pending.content)
      } else {
        setMessages((current) => current.map((item) => (item.id === pending.responseID
          ? {
              ...item,
              streaming: false,
              stopped: 'stopped' as const,
              activities: settleActivities(item.activities ?? []),
            }
          : item)))
      }
    }
    setSending(false)
    setLiveMessage(announcement)
  }, [])

  /**
   * Sends a question. `base` replaces the transcript the question is appended
   * to — a retry passes the conversation without the turn being retried.
   */
  const send = useCallback(async (rawPrompt: string, base?: DisplayMessage[]) => {
    const prompt = rawPrompt.trim()
    if (!prompt || abortRef.current || !consentAccepted || !status || blockedReason) return

    const history = base ?? messagesRef.current
    const userMessage: DisplayMessage = { id: messageIDRef.current++, role: 'user', content: prompt }
    const assistantMessage: DisplayMessage = {
      id: messageIDRef.current++,
      role: 'assistant',
      content: '',
      streaming: true,
      activities: [],
    }
    // Abandoned turns are dropped as whole pairs before bounding: their answers
    // carry no signature (which the backend rejects) and removing only the
    // answer would leave two adjacent user turns, which boundAssistantHistory
    // treats as the end of the replayable suffix.
    const requestMessages = boundAssistantHistory(
      dropAbandonedTurns([...history, userMessage])
        .map(({ role, content, signature }) => ({ role, content, signature })),
    )
    const requestSessionID = sessionRef.current.id ?? undefined
    const controller = new AbortController()
    const requestID = ++requestIDRef.current
    abortRef.current = controller
    pendingRef.current = { id: userMessage.id, responseID: assistantMessage.id, content: prompt }
    setMessages([...history, userMessage, assistantMessage])
    // A retry leaves the composer alone: it may already hold the next question.
    if (!base) setDraft('')
    setCompletedAnnouncement('')
    setLiveMessage('Analyzing usage data…')
    setSending(true)

    const updateResponse = (update: (message: DisplayMessage) => DisplayMessage) => {
      setMessages((current) => current.map((message) => (
        message.id === assistantMessage.id ? update(message) : message
      )))
    }

    const onStreamEvent = (event: AssistantStreamEvent) => {
      if (controller.signal.aborted || requestID !== requestIDRef.current) return

      const foldActivity = () => {
        updateResponse((message) => ({
          ...message,
          activities: applyStreamEvent(message.activities ?? [], event),
        }))
      }

      switch (event.type) {
        case 'start':
          updateResponse((message) => ({ ...message, provider: event.provider, model: event.model }))
          setLiveMessage(`Connected to ${event.model}.`)
          break
        case 'round_start':
          if (event.round > 1 && !event.parent_call_id) {
            setLiveMessage(`Reasoning over the evidence (round ${event.round})…`)
          }
          break
        case 'content_delta':
          if (event.delta !== '') {
            updateResponse((message) => ({ ...message, content: message.content + event.delta }))
            setLiveMessage('Streaming the report…')
          }
          break
        case 'content_reset':
          updateResponse((message) => ({ ...message, content: '' }))
          setLiveMessage('Gathering analytics evidence…')
          break
        case 'tool_start':
          foldActivity()
          setLiveMessage(`Running ${humanizeAgentName(event.name)}…`)
          break
        case 'tool_finish':
          foldActivity()
          setLiveMessage(`${humanizeAgentName(event.name)} ${event.ok ? 'completed.' : 'failed safely.'}`)
          break
        case 'subagent_start':
          foldActivity()
          setLiveMessage(`${event.subagent.title || humanizeAgentName(event.subagent.agent)} is investigating…`)
          break
        case 'subagent_finish':
          foldActivity()
          setLiveMessage(
            `${event.subagent.title || humanizeAgentName(event.subagent.agent)} ${event.ok ? 'reported a finding.' : 'could not finish.'}`,
          )
          break
        case 'complete':
          break
        case 'error':
          setLiveMessage('')
          break
      }
    }

    try {
      const response = await streamAssistantChat({
        messages: requestMessages,
        context,
        consent_version: status.consent_version,
        consent_token: status.consent_token,
        selection_revision: status.selection_revision,
        session_id: requestSessionID,
      }, onStreamEvent, controller.signal)
      if (controller.signal.aborted || requestID !== requestIDRef.current) return
      const content = response.message.content
      if (!content.trim()) throw new Error('The analytics assistant returned an empty response.')
      pendingRef.current = null
      updateResponse((message) => {
        // Canonical records replace live activities so restored and live
        // conversations render identically; fall back to the streamed ones.
        const activities = response.tool_calls.length > 0 || response.subagents.length > 0
          ? activitiesFromRecords(response.tool_calls, response.subagents)
          : settleActivities(message.activities ?? [])
        return {
          id: assistantMessage.id,
          role: 'assistant',
          content,
          signature: response.message.signature,
          activities,
          usage: response.usage,
          rounds: response.rounds,
          durationMs: response.duration_ms,
          provider: response.provider,
          model: response.model,
        }
      })
      const current = sessionRef.current
      applySession({
        id: response.session_id ?? current.id,
        title: response.session_title ?? current.title,
        usage: response.session_usage ?? current.usage,
      })
      setCompletedAnnouncement(`Analytics assistant: ${content}`)
      setLiveMessage(`Response complete with ${response.model || status.model || 'the configured model'}.`)
      callbacksRef.current.onAnswerComplete()
    } catch (caught) {
      if (controller.signal.aborted || requestID !== requestIDRef.current) return
      pendingRef.current = null
      const reason = caught instanceof Error ? caught.message : 'The analytics request failed.'
      const errorReason = caught instanceof ApiClientError || caught instanceof AssistantStreamRemoteError
        ? caught.reason
        : undefined
      // The turn stays in the transcript with its reason and a retry. Removing
      // it would lose the question; reporting it elsewhere would separate the
      // error from what it is about.
      updateResponse((message) => ({
        ...message,
        streaming: false,
        stopped: 'failed' as const,
        error: reason,
        ...(errorReason ? { errorReason } : {}),
        activities: settleActivities(message.activities ?? []),
      }))
      if (caught instanceof ApiClientError && caught.status === 409) {
        callbacksRef.current.onSelectionConflict()
      }
      setLiveMessage(`The answer failed: ${reason}`)
    } finally {
      if (requestID === requestIDRef.current) {
        abortRef.current = null
        setSending(false)
      }
    }
  }, [applySession, blockedReason, consentAccepted, context, status])

  /** Asks the last question again, replacing the stopped or failed turn. */
  const retry = useCallback((responseID: number) => {
    const current = messagesRef.current
    const index = current.findIndex((item) => item.id === responseID)
    // Only the newest turn can be retried: re-asking an older question would
    // reorder a conversation the model has already answered past.
    if (index < 1 || index !== current.length - 1) return
    const question = current[index - 1]
    if (question.role !== 'user' || !current[index].stopped) return
    void send(question.content, current.slice(0, index - 1))
  }, [send])

  const reset = useCallback((announcement = 'New conversation started.') => {
    if (abortRef.current) stop('')
    loadAbortRef.current?.abort()
    setLoadingSession(false)
    setMessages([])
    setDraft('')
    setCompletedAnnouncement('')
    applySession(EMPTY_SESSION)
    setLiveMessage(announcement)
  }, [applySession, stop])

  /** Opens a saved conversation in place of the current one. */
  const loadSession = useCallback(async (id: string): Promise<LoadSessionResult> => {
    loadAbortRef.current?.abort()
    const controller = new AbortController()
    loadAbortRef.current = controller
    setLoadingSession(true)
    try {
      const detail = await getAssistantSession(id, controller.signal)
      if (controller.signal.aborted) return 'aborted'
      // Only now is the current turn given up: a load that fails must leave
      // the conversation on screen exactly as it was.
      if (abortRef.current) stop('')
      // A restored conversation must show exactly what the live turn showed:
      // its evidence trail, its specialist findings, and what it cost.
      const restored: DisplayMessage[] = detail.messages.map((message) => ({
        id: messageIDRef.current++,
        role: message.role,
        content: message.content,
        signature: message.signature,
        ...(message.role === 'assistant' ? {
          activities: activitiesFromStoredMessage(message),
          usage: message.usage,
          rounds: message.rounds,
          durationMs: message.duration_ms,
          provider: message.provider,
          model: message.model,
        } : {}),
      }))
      setMessages(restored)
      setCompletedAnnouncement('')
      applySession({ id: detail.session.id, title: detail.session.title, usage: detail.session.usage })
      setLiveMessage(`Opened conversation: ${detail.session.title}`)
      return 'loaded'
    } catch (caught) {
      if (controller.signal.aborted) return 'aborted'
      return caught instanceof ApiClientError && caught.status === 404 ? 'missing' : 'failed'
    } finally {
      if (loadAbortRef.current === controller) {
        loadAbortRef.current = null
        setLoadingSession(false)
      }
    }
  }, [applySession, stop])

  /** A saved conversation was renamed elsewhere; keep the open one's title in step. */
  const syncTitle = useCallback((id: string, title: string) => {
    if (sessionRef.current.id !== id) return
    const next = { ...sessionRef.current, title }
    sessionRef.current = next
    setSession(next)
  }, [])

  /** A saved conversation was deleted; if it is the open one, start over. */
  const forget = useCallback((id: string | null) => {
    if (id !== null && sessionRef.current.id !== id) return
    if (sessionRef.current.id === null) return
    reset('')
  }, [reset])

  /** Says something through the panel's live region, replacing what it held. */
  const announce = useCallback((message: string) => {
    setCompletedAnnouncement('')
    setLiveMessage(message)
  }, [])

  return {
    messages,
    draft,
    setDraft,
    sending,
    liveMessage,
    completedAnnouncement,
    session,
    loadingSession,
    send,
    stop,
    retry,
    reset,
    loadSession,
    syncTitle,
    forget,
    announce,
  }
}

export type AssistantConversation = ReturnType<typeof useAssistantConversation>
