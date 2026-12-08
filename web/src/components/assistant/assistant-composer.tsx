import { useEffect, useLayoutEffect, type FormEvent, type ReactNode, type RefObject } from 'react'
import { Icon } from '../vael/icon'

const MAX_PROMPT_LENGTH = 4_000
// The counter only earns its space once the limit is in sight.
const COUNTER_THRESHOLD = Math.round(MAX_PROMPT_LENGTH * 0.8)
const COMPOSER_MAX_HEIGHT = 180

/**
 * The question field with everything that shapes an answer beside it: the
 * model that will answer and the dashboard selection it will answer about.
 * One button sends, and becomes Stop while an answer is on its way.
 */
export function AssistantComposer({
  draft,
  onDraftChange,
  onSubmit,
  onStop,
  sending,
  blockedReason,
  notice,
  onDismissNotice,
  inputRef,
  contextLabel,
  modelPicker,
}: {
  draft: string
  onDraftChange: (value: string) => void
  onSubmit: () => void
  onStop: () => void
  sending: boolean
  /** Why a question cannot be sent right now (an unfinished date range, say), or null. */
  blockedReason: string | null
  /** A problem that is not about one turn, such as a model switch that failed. */
  notice: string | null
  onDismissNotice: () => void
  inputRef: RefObject<HTMLTextAreaElement | null>
  contextLabel: string
  modelPicker: ReactNode
}) {
  const canSend = !sending && draft.trim() !== '' && blockedReason === null

  // Grow the field with its content instead of parking it at a fixed height
  // with an inner scrollbar. Resetting to auto first lets it shrink again when
  // the draft is cleared on send; the scrollbar only appears past the cap.
  useLayoutEffect(() => {
    const element = inputRef.current
    if (!element) return
    element.style.height = 'auto'
    const needed = element.scrollHeight
    element.style.height = `${Math.min(needed, COMPOSER_MAX_HEIGHT)}px`
    element.style.overflowY = needed > COMPOSER_MAX_HEIGHT ? 'auto' : 'hidden'
  }, [draft, inputRef])

  // A narrower panel wraps the same text onto more lines.
  useEffect(() => {
    const element = inputRef.current
    if (!element || typeof ResizeObserver === 'undefined') return
    let width = element.clientWidth
    const observer = new ResizeObserver(() => {
      if (element.clientWidth === width) return
      width = element.clientWidth
      element.style.height = 'auto'
      const needed = element.scrollHeight
      element.style.height = `${Math.min(needed, COMPOSER_MAX_HEIGHT)}px`
      element.style.overflowY = needed > COMPOSER_MAX_HEIGHT ? 'auto' : 'hidden'
    })
    observer.observe(element)
    return () => observer.disconnect()
  }, [inputRef])

  const handleSubmit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    if (canSend) onSubmit()
  }

  return (
    <form className="analytics-assistant-composer" onSubmit={handleSubmit}>
      {(notice || blockedReason) && (
        <div className="analytics-assistant-composer-notice" role="alert">
          <Icon name="alert-triangle" size={14} />
          <span>{notice ?? blockedReason}</span>
          {notice && (
            <button type="button" aria-label="Dismiss" title="Dismiss" onClick={onDismissNotice}>
              <Icon name="x" size={13} />
            </button>
          )}
        </div>
      )}
      <div className="analytics-assistant-composer-box">
        <label htmlFor="analytics-assistant-input" className="analytics-assistant-sr-only">Ask about usage analytics</label>
        <textarea
          ref={inputRef}
          id="analytics-assistant-input"
          value={draft}
          maxLength={MAX_PROMPT_LENGTH}
          rows={1}
          placeholder="Ask for a report or a usage insight…"
          aria-describedby="analytics-assistant-hint"
          onChange={(event) => onDraftChange(event.target.value)}
          onKeyDown={(event) => {
            // Enter during IME composition confirms a candidate; it is not a send.
            if (event.key !== 'Enter' || event.shiftKey || event.nativeEvent.isComposing) return
            event.preventDefault()
            if (canSend) onSubmit()
          }}
        />
        <div className="analytics-assistant-composer-toolbar">
          {modelPicker}
          <span className="analytics-assistant-context" title={`Answers are about: ${contextLabel}`}>
            <Icon name="filter" size={11} />
            <span>{contextLabel}</span>
          </span>
          {sending ? (
            <button
              type="button"
              className="analytics-assistant-send stop"
              aria-label="Stop the answer"
              title="Stop the answer"
              onClick={onStop}
            >
              <Icon name="square" size={13} fill="currentColor" />
            </button>
          ) : (
            <button
              type="submit"
              className="analytics-assistant-send"
              aria-label="Send question"
              title={blockedReason ?? 'Send question'}
              disabled={!canSend}
            >
              <Icon name="arrow-up" size={16} stroke={2.2} />
            </button>
          )}
        </div>
      </div>
      <div className="analytics-assistant-composer-hint" id="analytics-assistant-hint">
        <span className="analytics-assistant-composer-keys">
          {sending ? 'You can draft the next question while this one is answered.' : 'Enter to send · Shift+Enter for a new line'}
        </span>
        {draft.length >= COUNTER_THRESHOLD && (
          <span className={`analytics-assistant-composer-count${draft.length >= MAX_PROMPT_LENGTH ? ' full' : ''}`}>
            {draft.length.toLocaleString()} / {MAX_PROMPT_LENGTH.toLocaleString()}
          </span>
        )}
      </div>
    </form>
  )
}
