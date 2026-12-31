import assert from 'node:assert/strict'
import test from 'node:test'
import { costCoverage, isEstimatedCost, sumCosts } from './cost-provenance.ts'
import { formatCostCoverage, formatCostCoverageDetail, formatCurrencyWithProvenance, getCostLabel } from './format.ts'

// Codex over 7 days on 2026-12-31: 64,952 requests priced at API rates and 8,883
// for models without a published price, which makes the aggregate "mixed".
const CODEX = { status: 'mixed', computed_count: 64952, estimated_count: 64952, missing_count: 8883 } as const

test('an estimate keeps its marker when some requests have no price', () => {
  assert.equal(isEstimatedCost('mixed', CODEX), true)
  assert.equal(getCostLabel('mixed', CODEX), 'Est. cost')
  assert.equal(formatCurrencyWithProvenance(14187.58, 'mixed', CODEX), '≈ $14,187.58')
})

test('a total that leaves requests out says how many have a price', () => {
  assert.equal(formatCostCoverage('mixed', CODEX), '88% of requests priced')
  assert.equal(formatCostCoverageDetail('mixed', CODEX), '8,883 of 73,835 requests have no price and are not included')
})

test('computed costs with a negligible gap stay plain', () => {
  // Claude Code over the same days: 50 of 72,858 requests without usage.
  const claude = { status: 'mixed', computed_count: 72808, missing_count: 50 } as const
  assert.equal(isEstimatedCost('mixed', claude), false)
  assert.equal(costCoverage('mixed', claude), null)
  assert.equal(formatCurrencyWithProvenance(9031.77, 'mixed', claude), '$9,031.77')
})

test('coverage never rounds up to 100% and is not offered without a price', () => {
  assert.equal(costCoverage('mixed', { status: 'mixed', computed_count: 989, missing_count: 11 })?.percent, 99)
  assert.equal(costCoverage('mixed', { status: 'mixed', computed_count: 990, missing_count: 10 })?.percent, 99)
  assert.equal(costCoverage('missing', { status: 'missing', missing_count: 8763 }), null)
  assert.equal(costCoverage('reported', undefined), null)
})

test('summed costs keep the request counts and the estimate marker', () => {
  const total = sumCosts([
    { cost_status: 'estimated_api_equivalent', cost_provenance: { status: 'estimated_api_equivalent', computed_count: 4, estimated_count: 4 } },
    { cost_status: 'missing', cost_provenance: { status: 'missing', missing_count: 6 } },
  ])
  assert.equal(total.status, 'mixed')
  assert.equal(isEstimatedCost(total.status, total.provenance), true)
  assert.equal(costCoverage(total.status, total.provenance)?.percent, 40)
  assert.deepEqual(sumCosts([]), {})
})
