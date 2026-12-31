/* What a cost figure has to disclose about itself. Where the money comes from
   and how much of the usage it covers are separate facts: a total can be an
   estimate, incomplete, both, or neither. The aggregate status alone cannot say
   which, because one request without a price turns "estimated" into "mixed". */
import type { CostProvenance, CostStatus } from '../types/api.ts'

/**
 * Share of requests without a price from which a total is marked as incomplete.
 * Below it the gap would not change how the figure reads. The TUI applies the
 * same threshold (costGapShare in internal/tui/render_helpers.go).
 */
export const COST_GAP_SHARE = 0.01

export function resolveCostStatus(status?: CostStatus, provenance?: CostProvenance): CostStatus | undefined {
  return status ?? provenance?.status
}

function isEstimateStatus(status: CostStatus | undefined): boolean {
  return status === 'approximate' || status === 'estimated_api_equivalent'
}

/** True when any of the money is API-equivalent or approximate pricing, not billed spend. */
export function isEstimatedCost(status?: CostStatus, provenance?: CostProvenance): boolean {
  const resolved = resolveCostStatus(status, provenance)
  if (resolved === 'missing') return false
  return isEstimateStatus(resolved) || (provenance?.estimated_count ?? 0) > 0
}

export interface CostCoverage {
  priced: number
  unpriced: number
  total: number
  /** Whole percent of requests with a price; a gap never reads as 100%. */
  percent: number
}

/** The requests behind a total that have a price; null when nothing worth mentioning is missing. */
export function costCoverage(status?: CostStatus, provenance?: CostProvenance): CostCoverage | null {
  if (!provenance || resolveCostStatus(status, provenance) === 'missing') return null
  const unpriced = provenance.missing_count ?? 0
  const priced = (provenance.computed_count ?? 0) + (provenance.reported_count ?? 0)
  const total = priced + unpriced
  if (unpriced <= 0 || unpriced / total < COST_GAP_SHARE) return null
  return { priced, unpriced, total, percent: Math.min(99, Math.round((priced / total) * 100)) }
}

type CostTagged = { cost_status?: CostStatus; cost_provenance?: CostProvenance }

/** Status and request counts of several costs added together. */
export function sumCosts(items: CostTagged[]): { status?: CostStatus; provenance?: CostProvenance } {
  const statuses = items
    .map((item) => resolveCostStatus(item.cost_status, item.cost_provenance))
    .filter((status): status is CostStatus => Boolean(status))
  if (statuses.length === 0) return {}
  const status = statuses.every((candidate) => candidate === statuses[0]) ? statuses[0] : 'mixed'
  if (items.length === 1) return { status, provenance: items[0].cost_provenance }

  const provenance: CostProvenance = { status, missing_count: 0, computed_count: 0, reported_count: 0, estimated_count: 0 }
  for (const item of items) {
    const own = item.cost_provenance
    provenance.missing_count! += own?.missing_count ?? 0
    provenance.computed_count! += own?.computed_count ?? 0
    provenance.reported_count! += own?.reported_count ?? 0
    // A row can say it is an estimate through its status alone.
    provenance.estimated_count! += own?.estimated_count ?? (isEstimateStatus(resolveCostStatus(item.cost_status, own)) ? own?.computed_count ?? 1 : 0)
  }
  return { status, provenance }
}
