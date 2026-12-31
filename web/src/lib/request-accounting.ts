import type { RequestAccounting, TraceCoverage, UsageStatus, UsageUnavailableReason } from '../types/api.ts'
import { formatCount, formatInteger } from './format.ts'

export function traceCoverageLabel(coverage: TraceCoverage): string {
  switch (coverage) {
    case 'successful_only':
      return 'successful only'
    default:
      return coverage
  }
}

export function isIncompleteRequestAccounting(accounting: RequestAccounting): boolean {
  return accounting.usage_unavailable > 0 || accounting.trace_coverage !== 'complete'
}

/** Share of requests without usage from which the gap is worth a warning, not a note. */
export const USAGE_GAP_SHARE = 0.01

export interface AccountedSource {
  id: string
  label: string
  accounting: RequestAccounting
}

export interface UsageGapSummary {
  text: string
  /** True when the gap is large enough to change how the totals read. */
  notable: boolean
  /** The sources with something to disclose, in the order given. */
  sources: AccountedSource[]
}

function requestTotal(accounting: RequestAccounting): number {
  return accounting.usage_recorded + accounting.usage_recovered + accounting.usage_unavailable
}

function gapPercent(missing: number, total: number): string {
  const percent = (missing / total) * 100
  return percent < 0.1 ? '<0.1%' : `${percent.toFixed(1)}%`
}

/** One line covering every source; null when all of them are complete. */
export function summarizeUsageGaps(sources: AccountedSource[]): UsageGapSummary | null {
  const affected = sources.filter((source) => isIncompleteRequestAccounting(source.accounting))
  if (affected.length === 0) return null

  const missing = affected.reduce((sum, { accounting }) => sum + accounting.usage_unavailable, 0)
  if (missing === 0) {
    return { text: 'Some requests may not appear in the local logs.', notable: false, sources: affected }
  }
  // Measured against every source shown, because that is what the totals add up.
  const total = sources.reduce((sum, { accounting }) => sum + requestTotal(accounting), 0)
  return {
    text: `${formatInteger(missing)} of ${formatInteger(total)} requests have no token or cost data (${gapPercent(missing, total)}).`,
    notable: affected.some(({ accounting }) => accounting.usage_unavailable / requestTotal(accounting) >= USAGE_GAP_SHARE),
    sources: affected,
  }
}

/** What is missing from one source's records, and what that does to its totals. */
export function describeUsageGaps(accounting: RequestAccounting): string {
  const sentences: string[] = []
  const missing = accounting.usage_unavailable
  if (missing > 0) {
    const reasons = accounting.usage_unavailable_reasons
    const parts = [
      reasons.cancelled > 0 ? `${formatInteger(reasons.cancelled)} cancelled` : '',
      reasons.interrupted > 0 ? `${formatInteger(reasons.interrupted)} still open when the log ended` : '',
      reasons.failed > 0 ? `${formatInteger(reasons.failed)} failed or retried` : '',
      reasons.unknown > 0 ? `${formatInteger(reasons.unknown)} with no recorded cause` : '',
    ].filter(Boolean)
    sentences.push(
      `${formatInteger(missing)} of ${formatInteger(requestTotal(accounting))} requests have no token or cost data${parts.length > 0 ? `: ${parts.join(', ')}` : ''}.`,
      'They are left out of the token and cost totals, not counted as zero.',
    )
  }
  if (accounting.usage_recovered > 0) {
    sentences.push(`Usage for ${formatCount(accounting.usage_recovered, 'request')} was recovered from the end-of-step record.`)
  }
  switch (accounting.trace_coverage) {
    case 'successful_only':
      sentences.push('These logs only record successful requests, so failed ones cannot be counted.')
      break
    case 'mixed':
      sentences.push('Older logs only record successful requests, so some failed ones cannot be counted.')
      break
    case 'unknown':
      sentences.push('These logs do not show whether every request was recorded.')
      break
    default:
      break
  }
  return sentences.join(' ')
}

export function usageUnavailableReasonLabel(reason?: UsageUnavailableReason): string {
  switch (reason) {
    case 'cancelled':
      return 'Usage unavailable · cancelled'
    case 'interrupted':
      return 'Usage unavailable · log ended open'
    case 'failed':
      return 'Usage unavailable · failed/retried'
    default:
      return 'Usage unavailable · unexplained'
  }
}

export function usageUnavailableReasonDetail(reason?: UsageUnavailableReason, sourceLabel = 'This source'): string {
  switch (reason) {
    case 'cancelled':
      return `${sourceLabel} persisted a cancellation for this outbound request but no token usage evidence.`
    case 'interrupted':
      return `${sourceLabel}’s persisted log ended while this outbound request was still open; this does not prove that the process crashed.`
    case 'failed':
      return `${sourceLabel} recorded a failed or superseded attempt without persisted token usage.`
    default:
      return `${sourceLabel} persisted this outbound request but no terminal usage evidence explains the gap.`
  }
}

export function usageStatusLabel(status?: UsageStatus, reason?: UsageUnavailableReason): string {
  switch (status) {
    case 'recorded':
      return 'Usage recorded'
    case 'recovered':
      return 'Usage recovered'
    case 'unavailable':
      return usageUnavailableReasonLabel(reason)
    default:
      return 'Usage unknown'
  }
}
