import assert from 'node:assert/strict'
import test from 'node:test'
import { getPendingSourceInfo } from './use-source-state.ts'

test('provides generic pending source metadata for transcript-backed sources', () => {
  const claude = getPendingSourceInfo('claude_code')
  const codex = getPendingSourceInfo('codex')
  const kimi = getPendingSourceInfo('kimi_code')

  assert.equal(claude?.id, 'claude_code')
  assert.equal(claude?.available, false)
  assert.equal(claude?.privacy?.plaintext_transcripts, true)

  assert.equal(codex?.id, 'codex')
  assert.equal(codex?.label, 'Codex')
  assert.equal(codex?.available, false)
  assert.equal(codex?.kind, 'jsonl')
  assert.equal(codex?.read_only, true)
  assert.equal(codex?.local_only, true)
  assert.equal(codex?.privacy?.plaintext_transcripts, true)
  assert.equal(codex?.privacy?.redaction, true)
  assert.equal(codex?.cost_policy?.status, 'estimated_api_equivalent')
  assert.match(codex?.cost_policy?.note ?? '', /USD API-equivalent estimates/)
  assert.match(codex?.cost_policy?.note ?? '', /Fast uses Priority pricing/)
  assert.match(codex?.cost_policy?.note ?? '', /Flex uses Flex pricing/)
  assert.match(codex?.cost_policy?.note ?? '', /Tier unknown remains unknown and falls back to Standard pricing/)
  assert.match(codex?.cost_policy?.note ?? '', /not server-confirmed/)
  assert.match(codex?.cost_policy?.note ?? '', /not actual billed spend/i)

  assert.equal(kimi?.id, 'kimi_code')
  assert.equal(kimi?.label, 'Kimi Code')
  assert.equal(kimi?.available, false)
  assert.equal(kimi?.kind, 'jsonl')
  assert.equal(kimi?.privacy?.plaintext_transcripts, true)
  assert.equal(kimi?.privacy?.redaction, true)
  assert.equal(kimi?.cost_policy?.status, 'estimated_api_equivalent')
  assert.match(kimi?.cost_policy?.note ?? '', /not actual membership/i)

  const qwen = getPendingSourceInfo('qwen_code')
  assert.equal(qwen?.id, 'qwen_code')
  assert.equal(qwen?.label, 'Qwen Code')
  assert.equal(qwen?.available, false)
  assert.equal(qwen?.kind, 'jsonl')
  assert.equal(qwen?.privacy?.plaintext_transcripts, true)
  assert.equal(qwen?.privacy?.redaction, true)
  assert.equal(qwen?.cost_policy?.status, 'estimated_api_equivalent')
  assert.match(qwen?.cost_policy?.note ?? '', /not actual coding-plan or token plan spend/i)

  const pi = getPendingSourceInfo('pi')
  assert.equal(pi?.id, 'pi')
  assert.equal(pi?.label, 'Pi')
  assert.equal(pi?.available, false)
  assert.equal(pi?.kind, 'jsonl')
  assert.equal(pi?.read_only, true)
  assert.equal(pi?.local_only, true)
  assert.equal(pi?.privacy?.plaintext_transcripts, true)
  assert.equal(pi?.privacy?.redaction, true)
  assert.equal(pi?.cost_policy?.status, 'mixed')
  assert.match(pi?.cost_policy?.note ?? '', /local session logs/i)
})

test('does not fabricate pending metadata for OpenCode', () => {
  assert.equal(getPendingSourceInfo('opencode'), null)
})
