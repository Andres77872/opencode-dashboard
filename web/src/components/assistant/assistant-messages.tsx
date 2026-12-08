import { useCallback, useEffect, useRef, useState, type ReactNode } from 'react'
import { Icon } from '../vael/icon'
import { Markdown } from './markdown'
import { CopyButton } from './copy-button'
import { ActivityTrail } from './activity'
import { AssistantGlyph } from './assistant-glyph'
import { asSentence } from '../config/text'
import { countToolActivities, formatDurationMs, usageSummary } from '../../lib/assistant-activity'
import type { DisplayMessage } from './use-assistant-conversation'

/** Reports what one answer cost once the turn is complete. */
function MessageFooter({ message, providerName }: { message: DisplayMessage; providerName: (id: string) => string }) {
  const activities = message.activities ?? []
  const calls = countToolActivities(activities)
  const specialists = activities.filter((activity) => activity.kind === 'specialist').length
  const model = message.provider && message.model
    ? `${providerName(message.provider)} · ${message.model}`
    : message.model ?? ''
  const parts = [
    model,
    message.rounds ? `${message.rounds} ${message.rounds === 1 ? 'round' : 'rounds'}` : '',
    calls ? `${calls} ${calls === 1 ? 'call' : 'calls'}` : '',
    specialists ? `${specialists} ${specialists === 1 ? 'specialist' : 'specialists'}` : '',
    formatDurationMs(message.durationMs),
    usageSummary(message.usage),
  ].filter(Boolean)
  if (parts.length === 0) return null
  return <div className="analytics-assistant-message-footer">{parts.join(' · ')}</div>
}

/**
 * Failures that asking again cannot fix: the provider settings can. A rejected
 * key is the common one, and the one most worth naming on the button.
 */
const SETTINGS_FIXES: Record<string, { label: string; icon: 'key' | 'settings' }> = {
  authentication: { label: 'Update API key', icon: 'key' },
  model_unavailable: { label: 'Choose another model', icon: 'settings' },
  context_too_small: { label: 'Choose another model', icon: 'settings' },
  unavailable: { label: 'Provider settings', icon: 'settings' },
}

/** How a turn that never completed ended, and the way to ask again. */
function TurnOutcome({
  message,
  onRetry,
  onOpenSettings,
}: {
  message: DisplayMessage
  onRetry?: () => void
  onOpenSettings?: () => void
}) {
  const failed = message.stopped === 'failed'
  const fix = failed && message.errorReason ? SETTINGS_FIXES[message.errorReason] : undefined
  const showFix = fix !== undefined && onOpenSettings !== undefined
  return (
    <div className={`analytics-assistant-turn-outcome${failed ? ' failed' : ''}`} role={failed ? 'alert' : undefined}>
      <Icon name={failed ? 'alert-triangle' : 'square'} size={14} />
      <div>
        <strong>{failed ? 'This answer did not complete' : 'Stopped before the answer finished'}</strong>
        {failed && message.error && <p>{asSentence(message.error)}</p>}
        {!failed && message.content.trim() !== '' && <p>The text above is partial and is not sent back to the model.</p>}
        {(showFix || onRetry) && (
          <div className="analytics-assistant-turn-actions">
            {showFix && (
              <button type="button" className="analytics-assistant-retry primary" onClick={onOpenSettings}>
                <Icon name={fix.icon} size={12} />
                {fix.label}
              </button>
            )}
            {onRetry && (
              <button type="button" className="analytics-assistant-retry" onClick={onRetry}>
                <Icon name="refresh" size={12} />
                Retry
              </button>
            )}
          </div>
        )}
      </div>
    </div>
  )
}

function MessageRow({
  message,
  providerName,
  onRetry,
  onOpenSettings,
}: {
  message: DisplayMessage
  providerName: (id: string) => string
  onRetry?: () => void
  onOpenSettings?: () => void
}) {
  const assistant = message.role === 'assistant'
  const hasContent = message.content.length > 0
  const activities = assistant ? message.activities ?? [] : []
  // The copy target is message.content itself — the Markdown source the model
  // produced, which the renderer only ever reads. Copying never touches the DOM.
  const copyable = hasContent && !message.streaming
  return (
    <article
      className={`analytics-assistant-message ${assistant ? 'assistant' : 'user'}${message.streaming ? ' streaming' : ''}`}
      aria-busy={message.streaming || undefined}
    >
      {/* The bubble's side and colour already say who is speaking; the name is
          kept for assistive technology, which has neither. */}
      <span className="analytics-assistant-sr-only">{assistant ? 'Analytics assistant' : 'You'}</span>
      <ActivityTrail activities={activities} />
      {hasContent && (
        <div className={`analytics-assistant-message-content${assistant ? ' markdown' : ''}`}>
          {assistant ? (
            <Markdown content={message.content} streaming={message.streaming} />
          ) : (
            message.content
          )}
        </div>
      )}
      {message.streaming && !hasContent && activities.length === 0 && (
        <div className="analytics-assistant-thinking" role="status">
          <AssistantGlyph size={13} plain />
          <span>Starting the report</span>
          <i /><i /><i />
        </div>
      )}
      {message.stopped && <TurnOutcome message={message} onRetry={onRetry} onOpenSettings={onOpenSettings} />}
      {copyable && (
        <div className="analytics-assistant-message-trailer">
          {assistant && !message.stopped && <MessageFooter message={message} providerName={providerName} />}
          <div className="analytics-assistant-message-actions">
            <CopyButton
              value={message.content}
              label={assistant ? 'Copy markdown' : 'Copy question'}
              copiedLabel="Copied"
              // Beside a question the icon is enough; under an answer the
              // label says it is the Markdown source that gets copied.
              showLabel={assistant}
              iconSize={assistant ? 12 : 13}
            />
          </div>
        </div>
      )}
    </article>
  )
}

/**
 * The transcript. It follows the newest text while the reader is at the
 * bottom and stops following the moment they scroll up to read something —
 * a streaming answer must never pull the page out from under them.
 */
export function AssistantMessages({
  messages,
  sending,
  loading,
  providerName,
  onRetry,
  onOpenSettings,
  empty,
}: {
  messages: DisplayMessage[]
  sending: boolean
  /** A saved conversation is being opened in place of this one. */
  loading: boolean
  providerName: (id: string) => string
  onRetry: (messageID: number) => void
  /** Opens the provider settings, where a rejected key or model is fixed. */
  onOpenSettings?: () => void
  /** Shown instead of the transcript while the conversation has no messages. */
  empty: ReactNode
}) {
  const listRef = useRef<HTMLDivElement>(null)
  const followRef = useRef(true)
  const [atBottom, setAtBottom] = useState(true)

  useEffect(() => {
    const list = listRef.current
    if (list && followRef.current) list.scrollTop = list.scrollHeight
  }, [messages, sending])

  const onScroll = useCallback(() => {
    const list = listRef.current
    if (!list) return
    const following = list.scrollHeight - list.scrollTop - list.clientHeight < 40
    followRef.current = following
    setAtBottom(following)
  }, [])

  const jumpToLatest = useCallback(() => {
    const list = listRef.current
    if (!list) return
    followRef.current = true
    setAtBottom(true)
    list.scrollTo({ top: list.scrollHeight, behavior: 'smooth' })
  }, [])

  const lastIndex = messages.length - 1
  return (
    <div
      ref={listRef}
      className="analytics-assistant-messages"
      role="log"
      aria-label="Conversation"
      aria-live="off"
      aria-busy={sending || loading}
      tabIndex={0}
      onScroll={onScroll}
    >
      {loading && messages.length === 0 ? (
        <p className="analytics-assistant-messages-loading" role="status">Opening the conversation…</p>
      ) : messages.length === 0 ? empty : null}
      {messages.map((message, index) => (
        <MessageRow
          key={message.id}
          message={message}
          providerName={providerName}
          // Only the newest turn can be asked again; see the conversation hook.
          onRetry={message.stopped && index === lastIndex && !sending ? () => onRetry(message.id) : undefined}
          onOpenSettings={index === lastIndex ? onOpenSettings : undefined}
        />
      ))}
      {!atBottom && messages.length > 0 && (
        <button type="button" className="analytics-assistant-jump-latest" onClick={jumpToLatest}>
          <Icon name="arrow-down" size={13} />
          Jump to latest
        </button>
      )}
    </div>
  )
}
