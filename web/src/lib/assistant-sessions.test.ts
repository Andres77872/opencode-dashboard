import assert from 'node:assert/strict'
import test from 'node:test'
import {
  MAX_SESSION_TITLE_LENGTH,
  filterSessions,
  formatSessionTime,
  groupSessionsByDate,
  normalizeSessionTitle,
  sessionGroupKey,
  sessionMetaParts,
  sessionTurnCount,
} from './assistant-sessions.ts'
import type { AssistantChatSessionSummary } from '../types/assistant.ts'

// Built from local-time components so the calendar buckets are the same in
// whatever timezone the suite runs.
const NOW = new Date(2026, 4, 15, 14, 30)

function at(daysAgo: number, hour = 9): number {
  return new Date(2026, 4, 15 - daysAgo, hour).getTime()
}

function session(overrides: Partial<AssistantChatSessionSummary> & { id: string }): AssistantChatSessionSummary {
  return {
    title: 'Untitled',
    created_ms: 0,
    updated_ms: 0,
    message_count: 2,
    ...overrides,
  }
}

test('buckets follow calendar days in the viewer timezone, not 24-hour windows', () => {
  assert.equal(sessionGroupKey(at(0, 0), NOW), 'today')
  // 23:59 last night is fourteen and a half hours ago — still yesterday.
  assert.equal(sessionGroupKey(new Date(2026, 4, 14, 23, 59).getTime(), NOW), 'yesterday')
  assert.equal(sessionGroupKey(at(2), NOW), 'week')
  assert.equal(sessionGroupKey(at(7, 0), NOW), 'week')
  assert.equal(sessionGroupKey(at(8, 23), NOW), 'older')
})

test('grouping keeps the server order and omits empty buckets', () => {
  const groups = groupSessionsByDate([
    session({ id: 'a', updated_ms: at(0, 13) }),
    session({ id: 'b', updated_ms: at(0, 8) }),
    session({ id: 'c', updated_ms: at(30) }),
  ], NOW)

  assert.deepEqual(groups.map((group) => group.key), ['today', 'older'])
  assert.deepEqual(groups.map((group) => group.label), ['Today', 'Older'])
  assert.deepEqual(groups[0].sessions.map((item) => item.id), ['a', 'b'])
  assert.deepEqual(groups[1].sessions.map((item) => item.id), ['c'])
  assert.deepEqual(groupSessionsByDate([], NOW), [])
})

test('search matches every word across title, provider and model', () => {
  const sessions = [
    session({ id: 'a', title: 'Which projects use the most tokens?', provider: 'kimi', model: 'kimi-k2' }),
    session({ id: 'b', title: 'Tool failures this week', provider: 'minimax', model: 'MiniMax-M2' }),
    session({ id: 'c', title: 'Token trend by model' }),
  ]

  assert.deepEqual(filterSessions(sessions, 'tokens kimi').map((item) => item.id), ['a'])
  assert.deepEqual(filterSessions(sessions, 'TOKEN').map((item) => item.id), ['a', 'c'])
  assert.deepEqual(filterSessions(sessions, 'minimax-m2').map((item) => item.id), ['b'])
  assert.deepEqual(filterSessions(sessions, 'nothing matches'), [])
  // A blank query is not a filter: the whole list comes back, as a copy.
  const all = filterSessions(sessions, '   ')
  assert.deepEqual(all, sessions)
  assert.notEqual(all, sessions)
})

test('relative time steps from minutes to hours to a calendar date', () => {
  const now = NOW.getTime()
  assert.equal(formatSessionTime(now - 5_000, now), 'just now')
  assert.equal(formatSessionTime(now - 12 * 60_000, now), '12 min ago')
  assert.equal(formatSessionTime(now - 3 * 3_600_000, now), '3 h ago')
  assert.match(formatSessionTime(at(40), now), /2026/)
})

test('the meta line names the model, or says when several answered', () => {
  const now = NOW.getTime()
  assert.deepEqual(
    sessionMetaParts(session({ id: 'a', updated_ms: now - 60_000, turn_count: 1, model: 'kimi-k2' }), now),
    ['1 min ago', '1 question', 'kimi-k2'],
  )
  assert.deepEqual(
    sessionMetaParts(session({
      id: 'b', updated_ms: now - 2 * 3_600_000, turn_count: 3, model: 'kimi-k2',
      mixed_provider_models: true, subagent_count: 2,
    }), now),
    ['2 h ago', '3 questions', 'several models', '2 specialists'],
  )
})

test('turn count falls back to message pairs for records that predate it', () => {
  assert.equal(sessionTurnCount({ turn_count: 4, message_count: 20 }), 4)
  assert.equal(sessionTurnCount({ message_count: 5 }), 3)
  assert.equal(sessionTurnCount({ message_count: 0 }), 0)
})

test('a rename is normalized the way the server stores it', () => {
  assert.equal(normalizeSessionTitle('  Weekly   token\n\treport  '), 'Weekly token report')
  assert.equal(normalizeSessionTitle('   \n\t '), '')

  const long = normalizeSessionTitle('x'.repeat(200))
  assert.equal(Array.from(long).length, MAX_SESSION_TITLE_LENGTH)
  assert.ok(long.endsWith('…'))

  // Counted in characters, not UTF-16 units: an emoji is one, and is never split.
  const emoji = normalizeSessionTitle('😀'.repeat(MAX_SESSION_TITLE_LENGTH))
  assert.equal(Array.from(emoji).length, MAX_SESSION_TITLE_LENGTH)
  assert.equal(emoji.endsWith('…'), false)
})
