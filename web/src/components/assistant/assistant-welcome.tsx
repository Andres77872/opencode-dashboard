import { Icon } from '../vael/icon'
import { AssistantGlyph } from './assistant-glyph'
import { humanizeAgentName } from '../../lib/assistant-activity'
import type { AssistantStatusResponse } from '../../types/assistant'

const QUICK_PROMPTS = [
  { icon: 'file-text', prompt: 'Summarize my usage for this period.' },
  { icon: 'trending-up', prompt: 'What changed most recently?' },
  { icon: 'cpu', prompt: 'Which models and projects use the most tokens?' },
  { icon: 'wrench', prompt: 'Which tools fail most often?' },
] as const

/** The empty conversation: what the assistant is for and four ways to start. */
export function AssistantWelcome({
  status,
  contextLabel,
  disabled,
  onPrompt,
}: {
  status: AssistantStatusResponse
  /** "Overview · All sources · Last 30 days" — what a question is answered about. */
  contextLabel: string
  disabled: boolean
  onPrompt: (prompt: string) => void
}) {
  const specialists = status.specialists ?? []
  return (
    <div className="analytics-assistant-welcome">
      <AssistantGlyph size={22} />
      <div>
        <h3>Ask about your agent usage</h3>
        <p>
          I build reports and surface patterns from the usage data in this dashboard. Answers follow what
          you are looking at: <strong>{contextLabel}</strong>.
        </p>
      </div>
      <div className="analytics-assistant-quick-prompts" role="group" aria-label="Suggested questions">
        {QUICK_PROMPTS.map(({ icon, prompt }) => (
          <button key={prompt} type="button" disabled={disabled} onClick={() => onPrompt(prompt)}>
            <Icon name={icon} size={15} />
            <span>{prompt}</span>
          </button>
        ))}
      </div>
      {specialists.length > 0 && (
        <details className="analytics-assistant-specialist-roster">
          <summary>
            <Icon name="chevron-right" size={13} />
            Deeper questions go to {specialists.length} {specialists.length === 1 ? 'specialist' : 'specialists'}
          </summary>
          <ul>
            {specialists.map((specialist) => (
              <li key={specialist.id}>
                <strong>{specialist.title || humanizeAgentName(specialist.id)}</strong>
                <span>{specialist.purpose}</span>
              </li>
            ))}
          </ul>
        </details>
      )}
    </div>
  )
}
