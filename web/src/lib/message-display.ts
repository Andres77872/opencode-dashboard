import type { MessageEntry, SourceID, SourceInfo } from '../types/api.ts'

type SourceLike = Pick<MessageEntry, 'source_id' | 'folded_assistant_calls' | 'folded_tool_calls' | 'folded_token_updates'>

// Every source now reports one message per API request (Claude Code and Codex were
// the last folded-interaction sources), so nothing folds multiple requests into a row.
function isGroupedInteractionSource(sourceId: SourceID | undefined): boolean {
  void sourceId
  return false
}

export function getHistoryTitle(sourceId: SourceID): string {
  return isGroupedInteractionSource(sourceId) ? 'Interactions history' : 'Messages history'
}

export function getSessionColumnLabel(sourceId: SourceID): string {
  return isGroupedInteractionSource(sourceId) ? 'Prompt / session' : 'Session'
}

export function getTotalRowLabel(sourceId: SourceID): string {
  return isGroupedInteractionSource(sourceId) ? 'interactions' : 'messages'
}

export function getEmptyHistoryCopy(sourceId: SourceID, sourceLabel: string): string {
  if (sourceId === 'claude_code') {
    return 'No Claude Code API requests were found in readable local transcripts for this Daily window.'
  }
  if (sourceId === 'codex') {
    return 'No Codex API requests were found in readable local transcripts for this Daily window.'
  }
  if (sourceId === 'kimi_code') {
    return 'No Kimi Code API requests were found in readable local wire logs for this Daily window.'
  }
  if (sourceId === 'qwen_code') {
    return 'No Qwen Code API requests were found in readable local transcripts or usage logs for this Daily window.'
  }
  if (sourceId === 'pi') {
    return 'No Pi API requests were found in readable local session transcripts for this Daily window.'
  }

  return `No ${sourceLabel} messages recorded for this Daily window yet.`
}

export function getDetailTitle(sourceId: SourceID, loading: boolean): string {
  if (isGroupedInteractionSource(sourceId)) {
    return loading ? 'Loading interaction detail' : 'Interaction detail'
  }

  return loading ? 'Loading request detail' : 'Request detail'
}

export function getDetailLoadingCopy(sourceId: SourceID): string {
  return isGroupedInteractionSource(sourceId)
    ? 'Fetching grouped interaction content…'
    : 'Fetching verbose request content…'
}

export function hasFoldedProvenanceCounts(message: SourceLike): boolean {
  return positiveCount(message.folded_token_updates) > 0 || positiveCount(message.folded_assistant_calls) > 0 || positiveCount(message.folded_tool_calls) > 0
}

export function getFoldedProvenanceText(message: SourceLike, selectedSourceId?: SourceID): string | null {
  const sourceId = message.source_id ?? selectedSourceId
  if (!isGroupedInteractionSource(sourceId)) {
    return null
  }

  const tokenUpdates = positiveCount(message.folded_token_updates)
  const assistantCalls = positiveCount(message.folded_assistant_calls)
  const toolCalls = positiveCount(message.folded_tool_calls)
  if (tokenUpdates === 0 && assistantCalls === 0 && toolCalls === 0) {
    return sourceId === 'codex'
      ? 'Grouped Codex interaction; folded activity counts unavailable.'
      : 'Grouped Claude Code interaction; folded call counts unavailable.'
  }

  const parts: string[] = []
  if (sourceId === 'codex' && tokenUpdates > 0) {
    parts.push(`${tokenUpdates} token ${tokenUpdates === 1 ? 'update' : 'updates'}`)
  }
  if (assistantCalls > 0) {
    parts.push(`${assistantCalls} assistant ${sourceId === 'codex' ? (assistantCalls === 1 ? 'message' : 'messages') : (assistantCalls === 1 ? 'call' : 'calls')}`)
  }
  if (toolCalls > 0) {
    parts.push(`${toolCalls} tool ${toolCalls === 1 ? 'call' : 'calls'}`)
  }

  return `Grouped ${sourceId === 'codex' ? 'Codex' : 'Claude Code'} interaction with ${joinParts(parts)} folded into one row.`
}

function positiveCount(value: number | undefined): number {
  return typeof value === 'number' && Number.isFinite(value) && value > 0 ? value : 0
}

function joinParts(parts: string[]): string {
  if (parts.length <= 1) {
    return parts[0] ?? ''
  }

  return `${parts.slice(0, -1).join(', ')} and ${parts[parts.length - 1]}`
}

/** Badge tone for a message role, shared by every list that shows one. */
export function getRoleTone(role: string | undefined): 'accent' | 'success' | 'warning' | 'neutral' {
  switch (role) {
    case 'assistant':
      return 'accent'
    case 'user':
      return 'success'
    case 'system':
      return 'warning'
    default:
      return 'neutral'
  }
}

/**
 * True for sources read from local transcript or wire-log files rather than a
 * database. Their empty states talk about "readable local transcripts".
 */
export function isTranscriptSource(source: Pick<SourceInfo, 'kind'> | null | undefined): boolean {
  return source?.kind === 'jsonl'
}
