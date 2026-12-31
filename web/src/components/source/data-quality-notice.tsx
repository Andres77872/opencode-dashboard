/* One line for every gap in the usage records, with the detail a click away.
   A banner per source pushed the figures it was about off the first screen,
   even when the gap was a few requests in tens of thousands. */
import { useId, useState } from 'react'
import { Icon } from '../vael/icon'
import { describeUsageGaps, summarizeUsageGaps, type AccountedSource } from '../../lib/request-accounting'

export function DataQualityNotice({ sources }: { sources: AccountedSource[] }) {
  const [expanded, setExpanded] = useState(false)
  const detailsId = useId()
  const summary = summarizeUsageGaps(sources)
  if (!summary) return null

  const { notable } = summary
  return (
    <section
      aria-label="Data quality"
      style={{
        border: '1px solid var(--border-subtle)',
        borderRadius: 'var(--radius-lg)',
        background: notable ? 'var(--warning-soft)' : 'var(--ink-850)',
      }}
    >
      <div style={{ display: 'flex', alignItems: 'center', gap: 10, padding: '4px 6px 4px 12px', minHeight: 38 }}>
        <Icon name={notable ? 'alert-triangle' : 'info'} size={15} color={notable ? 'var(--warning)' : 'var(--fg-muted)'} style={{ flexShrink: 0 }} />
        <span style={{ flex: 1, minWidth: 0, font: '400 12px/1.4 var(--font-ui)', color: 'var(--fg-secondary)' }}>{summary.text}</span>
        <button
          type="button"
          className="vael-link-button"
          aria-expanded={expanded}
          aria-controls={detailsId}
          onClick={() => setExpanded((value) => !value)}
        >
          {expanded ? 'Hide details' : 'Details'}
          <Icon name="chevron-down" size={14} style={{ transform: expanded ? 'rotate(180deg)' : 'none', transition: 'transform var(--dur-fast)' }} />
        </button>
      </div>
      {expanded && (
        <dl id={detailsId} style={{ margin: 0, padding: '10px 14px 12px', borderTop: '1px solid var(--border-subtle)', display: 'flex', flexDirection: 'column', gap: 10, font: '400 12px/1.5 var(--font-ui)' }}>
          {summary.sources.map((source) => (
            <div key={source.id}>
              <dt style={{ fontWeight: 600, color: 'var(--fg-primary)' }}>{source.label}</dt>
              <dd style={{ margin: 0, color: 'var(--fg-secondary)' }}>{describeUsageGaps(source.accounting)}</dd>
            </div>
          ))}
        </dl>
      )}
    </section>
  )
}
