import assert from 'node:assert/strict'
import test from 'node:test'
import {
  describeUsageGaps,
  isIncompleteRequestAccounting,
  summarizeUsageGaps,
  traceCoverageLabel,
  usageStatusLabel,
  usageUnavailableReasonDetail,
} from './request-accounting.ts'

const NO_REASONS = { cancelled: 0, interrupted: 0, failed: 0, unknown: 0 }

// The three sources that had something to disclose on 2026-12-31, over 7 days.
const CLAUDE = { id: 'claude_code', label: 'Claude Code', accounting: { usage_recorded: 72772, usage_recovered: 0, usage_unavailable: 50, usage_unavailable_reasons: { ...NO_REASONS, unknown: 50 }, trace_coverage: 'complete' } } as const
const CODEX = { id: 'codex', label: 'Codex', accounting: { usage_recorded: 72221, usage_recovered: 0, usage_unavailable: 130, usage_unavailable_reasons: { ...NO_REASONS, unknown: 130 }, trace_coverage: 'unknown' } } as const
const ANTIGRAVITY = { id: 'antigravity', label: 'Antigravity', accounting: { usage_recorded: 801, usage_recovered: 0, usage_unavailable: 0, usage_unavailable_reasons: NO_REASONS, trace_coverage: 'successful_only' } } as const

test('usage gaps across sources collapse into one line', () => {
  const summary = summarizeUsageGaps([CLAUDE, CODEX, ANTIGRAVITY])
  assert.equal(summary?.text, '180 of 145,974 requests have no token or cost data (0.1%).')
  assert.equal(summary?.notable, false)
  assert.deepEqual(summary?.sources.map((source) => source.id), ['claude_code', 'codex', 'antigravity'])
})

test('a source with every request accounted for is never described as having missing data', () => {
  const summary = summarizeUsageGaps([ANTIGRAVITY])
  assert.equal(summary?.notable, false)
  assert.doesNotMatch(summary?.text ?? '', /no token or cost data/)
  assert.equal(describeUsageGaps(ANTIGRAVITY.accounting), 'These logs only record successful requests, so failed ones cannot be counted.')
})

test('a gap in one source is notable even when the others dilute it', () => {
  const gappy = { ...CLAUDE, accounting: { ...CLAUDE.accounting, usage_recorded: 90, usage_unavailable: 10 } }
  assert.equal(summarizeUsageGaps([CODEX, gappy])?.notable, true)
})

test('complete sources need no notice', () => {
  const complete = { ...CLAUDE, accounting: { ...CLAUDE.accounting, usage_unavailable: 0, usage_unavailable_reasons: NO_REASONS } }
  assert.equal(summarizeUsageGaps([complete]), null)
  assert.equal(summarizeUsageGaps([]), null)
})

test('Kimi request accounting discloses unavailable usage as left out rather than zero', () => {
  const copy = describeUsageGaps({
    usage_recorded: 7,
    usage_recovered: 2,
    usage_unavailable: 3,
    usage_unavailable_reasons: { cancelled: 1, interrupted: 2, failed: 0, unknown: 0 },
    trace_coverage: 'mixed',
  })
  assert.match(copy, /3 of 12 requests have no token or cost data: 1 cancelled, 2 still open when the log ended\./)
  assert.match(copy, /not counted as zero/)
  assert.match(copy, /Usage for 2 requests was recovered/)
})

test('request coverage and usage provenance have stable user-facing labels', () => {
  assert.equal(traceCoverageLabel('successful_only'), 'successful only')
  assert.equal(usageStatusLabel('recorded'), 'Usage recorded')
  assert.equal(usageStatusLabel('recovered'), 'Usage recovered')
  assert.equal(usageStatusLabel('unavailable', 'interrupted'), 'Usage unavailable · log ended open')
  const none = { cancelled: 0, interrupted: 0, failed: 0, unknown: 0 }
  assert.equal(isIncompleteRequestAccounting({ usage_recorded: 1, usage_recovered: 0, usage_unavailable: 0, usage_unavailable_reasons: none, trace_coverage: 'complete' }), false)
  assert.equal(isIncompleteRequestAccounting({ usage_recorded: 1, usage_recovered: 0, usage_unavailable: 1, usage_unavailable_reasons: { ...none, unknown: 1 }, trace_coverage: 'complete' }), true)
  assert.equal(isIncompleteRequestAccounting({ usage_recorded: 1, usage_recovered: 0, usage_unavailable: 0, usage_unavailable_reasons: none, trace_coverage: 'successful_only' }), true)
})

test('usageUnavailableReasonDetail attributes cancellation and failure copy to the source label', () => {
  assert.match(usageUnavailableReasonDetail('cancelled', 'Pi'), /^Pi persisted a cancellation/i)
  assert.match(usageUnavailableReasonDetail('failed', 'Pi'), /^Pi recorded a failed/i)
  assert.match(usageUnavailableReasonDetail('interrupted', 'Kimi Code'), /^Kimi Code’s persisted log ended/i)
})
