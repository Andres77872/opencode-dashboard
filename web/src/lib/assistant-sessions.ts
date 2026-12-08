/* Pure helpers behind the saved-conversations list: filtering, date grouping
   and the one-line description of a conversation. Kept free of React so the
   rules are testable on their own. */
import { usageSummary } from './assistant-activity.ts'
import type { AssistantChatSessionSummary } from '../types/assistant'

export type SessionGroupKey = 'today' | 'yesterday' | 'week' | 'older'

export interface SessionGroup {
  key: SessionGroupKey
  label: string
  sessions: AssistantChatSessionSummary[]
}

const GROUP_ORDER: readonly SessionGroupKey[] = ['today', 'yesterday', 'week', 'older']

const GROUP_LABELS: Record<SessionGroupKey, string> = {
  today: 'Today',
  yesterday: 'Yesterday',
  week: 'Previous 7 days',
  older: 'Older',
}

/** Local midnight `daysAgo` days before `now`. Calendar days, not 24-hour windows. */
function localDayStart(now: Date, daysAgo: number): number {
  return new Date(now.getFullYear(), now.getMonth(), now.getDate() - daysAgo).getTime()
}

/** Which calendar bucket a conversation last changed in, in the viewer's timezone. */
export function sessionGroupKey(updatedMs: number, now: Date = new Date()): SessionGroupKey {
  if (updatedMs >= localDayStart(now, 0)) return 'today'
  if (updatedMs >= localDayStart(now, 1)) return 'yesterday'
  if (updatedMs >= localDayStart(now, 7)) return 'week'
  return 'older'
}

/**
 * Buckets conversations by when they last changed. The input order (newest
 * first, as the server returns it) is preserved inside each bucket, and empty
 * buckets are left out so the list never shows a heading with nothing under it.
 */
export function groupSessionsByDate(
  sessions: readonly AssistantChatSessionSummary[],
  now: Date = new Date(),
): SessionGroup[] {
  const buckets = new Map<SessionGroupKey, AssistantChatSessionSummary[]>()
  for (const session of sessions) {
    const key = sessionGroupKey(session.updated_ms, now)
    const bucket = buckets.get(key)
    if (bucket) bucket.push(session)
    else buckets.set(key, [session])
  }
  return GROUP_ORDER
    .filter((key) => buckets.has(key))
    .map((key) => ({ key, label: GROUP_LABELS[key], sessions: buckets.get(key) ?? [] }))
}

/**
 * Narrows the list to conversations matching every word of the query, looked
 * up in the title and in the provider and model that answered. Matching all
 * words (rather than the exact phrase) lets "tokens kimi" find a conversation
 * titled "Which projects use the most tokens?" answered by Kimi.
 */
export function filterSessions<T extends Pick<AssistantChatSessionSummary, 'title' | 'provider' | 'model'>>(
  sessions: readonly T[],
  query: string,
): T[] {
  const terms = query.toLowerCase().split(/\s+/).filter(Boolean)
  if (terms.length === 0) return [...sessions]
  return sessions.filter((session) => {
    const haystack = `${session.title} ${session.provider ?? ''} ${session.model ?? ''}`.toLowerCase()
    return terms.every((term) => haystack.includes(term))
  })
}

/** "just now", "12 min ago", "3 h ago", then a calendar date. */
export function formatSessionTime(updatedMs: number, nowMs: number = Date.now()): string {
  const elapsed = nowMs - updatedMs
  if (elapsed < 60_000) return 'just now'
  if (elapsed < 3_600_000) return `${Math.floor(elapsed / 60_000)} min ago`
  if (elapsed < 86_400_000) return `${Math.floor(elapsed / 3_600_000)} h ago`
  return new Date(updatedMs).toLocaleDateString(undefined, { month: 'short', day: 'numeric', year: 'numeric' })
}

/** How many questions a conversation holds; older records only stored messages. */
export function sessionTurnCount(session: Pick<AssistantChatSessionSummary, 'turn_count' | 'message_count'>): number {
  return session.turn_count ?? Math.ceil(session.message_count / 2)
}

/** Describes a saved conversation without needing to open it. */
export function sessionMetaParts(session: AssistantChatSessionSummary, nowMs: number = Date.now()): string[] {
  const turns = sessionTurnCount(session)
  const parts = [
    formatSessionTime(session.updated_ms, nowMs),
    `${turns} ${turns === 1 ? 'question' : 'questions'}`,
  ]
  if (session.mixed_provider_models) parts.push('several models')
  else if (session.model) parts.push(session.model)
  if (session.subagent_count) {
    parts.push(`${session.subagent_count} ${session.subagent_count === 1 ? 'specialist' : 'specialists'}`)
  }
  return parts
}

/** The full cost line for a tooltip: everything the compact row leaves out. */
export function sessionUsageLine(session: AssistantChatSessionSummary): string {
  return usageSummary(session.usage)
}

export const MAX_SESSION_TITLE_LENGTH = 80

/**
 * What a rename will actually store: whitespace collapsed and bounded the same
 * way the server does it, so the field can show the limit before submitting.
 * Returns an empty string for a title that would be rejected.
 */
export function normalizeSessionTitle(raw: string): string {
  const collapsed = raw.split(/\s+/).filter(Boolean).join(' ')
  const characters = Array.from(collapsed)
  if (characters.length <= MAX_SESSION_TITLE_LENGTH) return collapsed
  return `${characters.slice(0, MAX_SESSION_TITLE_LENGTH - 1).join('').trimEnd()}…`
}
