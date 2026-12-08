import type { RefObject } from 'react'
import { Icon } from '../vael/icon'
import type { AssistantStatusResponse } from '../../types/assistant'

// The two lists below are the whole disclosure. They are kept as short,
// separate statements so each can be checked on its own: a single paragraph
// naming fourteen kinds of data was accurate but could not be scanned.
const SENT = [
  'Your conversation with the assistant.',
  'The aggregate usage metrics an answer needs, with the model, provider and tool names behind those numbers.',
  'Project names, without their directories.',
  'The dashboard view you are on, the selected source, the selected preset or custom date range, and your browser timezone.',
  'Aggregate UTC day and hour bucket labels.',
  'Opaque session references, when an answer ranks sessions.',
  'For integrity audits: normalized source scan counts, request-accounting evidence and sanitized cache-health flags.',
] as const

const NEVER_SENT = [
  'Coding transcripts and prompts.',
  'Session titles and file paths.',
  'Raw diagnostics or errors.',
  'Raw event timestamps and per-session activity timestamps.',
  'Raw request and session identifiers.',
  'Raw configuration and secrets.',
] as const

/**
 * Shown once per consent version, before the first question: where questions
 * go and exactly what travels with them. The actions stay pinned under the
 * scrolling text so the choice is reachable without reading to the end first.
 */
export function AssistantDisclosure({
  status,
  providerName,
  onAccept,
  onCancel,
  acceptRef,
}: {
  status: AssistantStatusResponse
  /** Display name of the selected provider, when the catalog knows it. */
  providerName: string
  onAccept: () => void
  onCancel: () => void
  acceptRef: RefObject<HTMLButtonElement | null>
}) {
  const destination = status.destination_label || 'the selected provider'
  return (
    <div className="analytics-assistant-disclosure">
      <div className="analytics-assistant-disclosure-body" tabIndex={0} aria-label="What the assistant sends">
        <div className="analytics-assistant-disclosure-intro">
          <span className="analytics-assistant-disclosure-icon" aria-hidden="true">
            <Icon name="shield" size={20} />
          </span>
          <div>
            <h3>Before you start</h3>
            <p>Answers come from a model outside this dashboard. This is what leaves this machine when you ask a question.</p>
          </div>
        </div>

        <dl className="analytics-assistant-destination">
          <div>
            <dt>Sent to</dt>
            <dd>{destination}</dd>
          </div>
          <div>
            <dt>Model</dt>
            <dd>{[providerName, status.model].filter(Boolean).join(' · ')}</dd>
          </div>
        </dl>

        <section className="analytics-assistant-disclosure-list sent" aria-labelledby="analytics-assistant-sent">
          <h4 id="analytics-assistant-sent">
            <Icon name="arrow-up-right" size={14} />
            Sent with your questions
          </h4>
          <ul>
            {SENT.map((item) => <li key={item}>{item}</li>)}
          </ul>
        </section>

        <section className="analytics-assistant-disclosure-list withheld" aria-labelledby="analytics-assistant-withheld">
          <h4 id="analytics-assistant-withheld">
            <Icon name="x" size={14} />
            Never sent
          </h4>
          <ul>
            {NEVER_SENT.map((item) => <li key={item}>{item}</li>)}
          </ul>
        </section>

        {status.privacy_notice && <p className="analytics-assistant-privacy-note">{status.privacy_notice}</p>}

        {status.capabilities.length > 0 && (
          <details className="analytics-assistant-capabilities">
            <summary>
              <Icon name="chevron-right" size={13} />
              What the assistant can look up ({status.capabilities.length})
            </summary>
            <div>
              {status.capabilities.map((capability) => <span key={capability}>{capability}</span>)}
            </div>
          </details>
        )}
      </div>

      <div className="analytics-assistant-disclosure-actions">
        <button type="button" className="analytics-assistant-button secondary" onClick={onCancel}>Not now</button>
        <button ref={acceptRef} type="button" className="analytics-assistant-button primary" onClick={onAccept}>
          Agree and continue
        </button>
      </div>
    </div>
  )
}
