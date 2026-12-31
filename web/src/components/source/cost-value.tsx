/* A cost in a table cell. The amount carries its estimate marker; when enough
   requests have no price for the total to fall short, a second line says how
   much of the usage it covers. */
import { formatCompactCurrencyWithProvenance, formatCostCoverageDetail, formatCurrencyExact, isMissingCost } from '../../lib/format'
import { costCoverage } from '../../lib/cost-provenance'
import type { CostProvenance, CostStatus } from '../../types/api'

export function CostValue({ value, status, provenance }: { value: number; status?: CostStatus; provenance?: CostProvenance }) {
  const coverage = costCoverage(status, provenance)
  const title = isMissingCost(status, provenance)
    ? undefined
    : [formatCurrencyExact(value), formatCostCoverageDetail(status, provenance)].filter(Boolean).join(' · ')
  return (
    <span title={title} style={{ display: 'inline-flex', flexDirection: 'column', alignItems: 'flex-end', gap: 4 }}>
      {formatCompactCurrencyWithProvenance(value, status, provenance)}
      {coverage && <span style={{ font: '400 11px/1 var(--font-ui)', color: 'var(--fg-muted)' }}>{coverage.percent}% priced</span>}
    </span>
  )
}
