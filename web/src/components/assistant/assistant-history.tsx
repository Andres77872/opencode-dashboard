import { useEffect, useMemo, useRef, useState } from 'react'
import { Icon } from '../vael/icon'
import { ConfirmDialog } from '../vael/dialog'
import { AssistantRenameField } from './assistant-rename-field'
import {
  filterSessions,
  groupSessionsByDate,
  sessionMetaParts,
  sessionUsageLine,
} from '../../lib/assistant-sessions'
import type { AssistantChatSessionSummary } from '../../types/assistant'
import type { AssistantSessions } from './use-assistant-sessions'

function SessionRow({
  session,
  active,
  busy,
  renaming,
  onSelect,
  onStartRename,
  onRename,
  onCancelRename,
  onDelete,
}: {
  session: AssistantChatSessionSummary
  active: boolean
  busy: boolean
  renaming: boolean
  onSelect: () => void
  onStartRename: () => void
  onRename: (title: string) => Promise<string | null>
  onCancelRename: () => void
  onDelete: () => void
}) {
  if (renaming) {
    return (
      <li className="analytics-assistant-history-row renaming">
        <AssistantRenameField title={session.title} onSubmit={onRename} onCancel={onCancelRename} />
      </li>
    )
  }
  const usage = sessionUsageLine(session)
  return (
    <li
      className={`analytics-assistant-history-row${active ? ' active' : ''}`}
      data-session-id={session.id}
      aria-busy={busy || undefined}
    >
      <button
        type="button"
        className="analytics-assistant-history-item"
        onClick={onSelect}
        disabled={busy}
        aria-current={active ? 'true' : undefined}
        title={usage ? `${session.title}\n${usage}` : session.title}
      >
        <span className="analytics-assistant-history-title">
          <span>{session.title}</span>
          {active && <span className="analytics-assistant-history-current">Open</span>}
        </span>
        <span className="analytics-assistant-history-meta">
          {busy ? 'Working…' : sessionMetaParts(session).join(' · ')}
        </span>
      </button>
      <span className="analytics-assistant-history-actions">
        <button
          type="button"
          aria-label={`Rename conversation ${session.title}`}
          title="Rename"
          disabled={busy}
          onClick={onStartRename}
        >
          <Icon name="pencil" size={13} />
        </button>
        <button
          type="button"
          className="danger"
          aria-label={`Delete conversation ${session.title}`}
          title="Delete"
          disabled={busy}
          onClick={onDelete}
        >
          <Icon name="trash" size={13} />
        </button>
      </span>
    </li>
  )
}

/**
 * Saved conversations: searchable, grouped by when they were last used, with
 * rename and delete on each row and one way to clear everything.
 */
export function AssistantHistory({
  store,
  activeSessionId,
  opening,
  openError,
  onSelect,
  onClose,
}: {
  store: AssistantSessions
  activeSessionId: string | null
  /** A conversation is being opened from this list. */
  opening: boolean
  openError: string | null
  onSelect: (id: string) => void
  onClose: () => void
}) {
  const { sessions, loading, loaded, error, busyIds, clearing, refresh, rename, remove, clearAll } = store
  const [query, setQuery] = useState('')
  const [renamingId, setRenamingId] = useState<string | null>(null)
  const [deleteCandidate, setDeleteCandidate] = useState<AssistantChatSessionSummary | null>(null)
  const [confirmClear, setConfirmClear] = useState(false)

  const [deleting, setDeleting] = useState(false)

  const matches = useMemo(() => filterSessions(sessions, query), [sessions, query])
  const groups = useMemo(() => groupSessionsByDate(matches), [matches])
  const searching = query.trim() !== ''
  const problem = error ?? openError

  const scrollRef = useRef<HTMLDivElement>(null)
  const backRef = useRef<HTMLButtonElement>(null)
  /** Focuses a conversation's row, or the back button when there is none to land on. */
  const focusRow = (id: string | null) => {
    const row = id === null
      ? null
      : Array.from(scrollRef.current?.querySelectorAll<HTMLElement>('[data-session-id]') ?? [])
        .find((element) => element.dataset.sessionId === id)
    ;(row?.querySelector<HTMLElement>('.analytics-assistant-history-item') ?? backRef.current)?.focus()
  }

  // A delete removes the button that opened its confirmation, so the dialog has
  // nothing to hand focus back to. This names the row to land on instead (null
  // is the back button); undefined means the dialog's own restore is right.
  const focusAfterDeleteRef = useRef<string | null | undefined>(undefined)
  useEffect(() => {
    const target = focusAfterDeleteRef.current
    if (target === undefined || deleteCandidate !== null || confirmClear) return
    focusAfterDeleteRef.current = undefined
    focusRow(target)
  })

  // The rename field takes focus with it when it closes; give it to the row
  // that was being renamed rather than dropping it on the page.
  const renamedRef = useRef<string | null>(null)
  useEffect(() => {
    const previous = renamedRef.current
    renamedRef.current = renamingId
    if (previous === null || renamingId !== null) return
    if (document.activeElement && document.activeElement !== document.body) return
    focusRow(previous)
  }, [renamingId])

  const confirmDelete = async () => {
    const target = deleteCandidate
    if (!target || deleting) return
    // The row that takes this one's place on screen: the next, else the previous.
    const index = matches.findIndex((session) => session.id === target.id)
    const neighbor = matches[index + 1] ?? matches[index - 1] ?? null
    setDeleting(true)
    const deleted = await remove(target.id)
    if (deleted) focusAfterDeleteRef.current = neighbor?.id ?? null
    setDeleting(false)
    setDeleteCandidate(null)
  }

  const confirmClearAll = async () => {
    if (clearing) return
    const cleared = await clearAll()
    if (cleared) {
      focusAfterDeleteRef.current = null
      setQuery('')
    }
    setConfirmClear(false)
  }

  return (
    <div className="analytics-assistant-history" role="region" aria-label="Saved conversations">
      <div className="analytics-assistant-history-header">
        <button ref={backRef} type="button" className="analytics-assistant-history-back" onClick={onClose}>
          <Icon name="chevron-left" size={15} />
          Back to chat
        </button>
        <strong>Saved conversations</strong>
      </div>

      {sessions.length > 0 && (
        <div className="analytics-assistant-history-search">
          <Icon name="search" size={14} />
          <input
            type="search"
            value={query}
            placeholder="Search by name or model…"
            aria-label="Search saved conversations"
            onChange={(event) => setQuery(event.target.value)}
          />
          {searching && (
            <button type="button" aria-label="Clear search" title="Clear search" onClick={() => setQuery('')}>
              <Icon name="x" size={13} />
            </button>
          )}
        </div>
      )}

      {problem && (
        <p className="analytics-assistant-history-problem" role="alert">
          <Icon name="alert-triangle" size={14} />
          <span>{problem}</span>
          {error && <button type="button" onClick={refresh}>Try again</button>}
        </p>
      )}

      <div ref={scrollRef} className="analytics-assistant-history-scroll" aria-busy={loading || opening}>
        {!loaded && loading && (
          <p className="analytics-assistant-history-empty" role="status">Loading saved conversations…</p>
        )}
        {loaded && sessions.length === 0 && !error && (
          <div className="analytics-assistant-history-empty">
            <Icon name="message-square" size={20} />
            <strong>No saved conversations yet</strong>
            <span>A conversation is saved on this machine as soon as its first answer completes.</span>
          </div>
        )}
        {sessions.length > 0 && matches.length === 0 && (
          <div className="analytics-assistant-history-empty">
            <strong>No conversation matches “{query.trim()}”</strong>
            <button type="button" className="analytics-assistant-link" onClick={() => setQuery('')}>Clear the search</button>
          </div>
        )}
        {groups.map((group) => (
          <section key={group.key} className="analytics-assistant-history-group" aria-label={group.label}>
            <h4>{group.label}</h4>
            <ul className="analytics-assistant-history-list">
              {group.sessions.map((session) => (
                <SessionRow
                  key={session.id}
                  session={session}
                  active={session.id === activeSessionId}
                  busy={busyIds.has(session.id) || clearing}
                  renaming={renamingId === session.id}
                  onSelect={() => onSelect(session.id)}
                  onStartRename={() => setRenamingId(session.id)}
                  onRename={(title) => rename(session.id, title)}
                  onCancelRename={() => setRenamingId(null)}
                  onDelete={() => setDeleteCandidate(session)}
                />
              ))}
            </ul>
          </section>
        ))}
      </div>

      {sessions.length > 0 && (
        <div className="analytics-assistant-history-footer">
          <span>
            {searching
              ? `${matches.length} of ${sessions.length} shown`
              : `${sessions.length} ${sessions.length === 1 ? 'conversation' : 'conversations'}, stored on this machine`}
          </span>
          <button type="button" disabled={clearing} onClick={() => setConfirmClear(true)}>
            <Icon name="trash" size={12} />
            {clearing ? 'Deleting…' : 'Delete all'}
          </button>
        </div>
      )}

      <ConfirmDialog
        open={deleteCandidate !== null}
        title="Delete this conversation?"
        confirmLabel="Delete"
        danger
        busy={deleting}
        onCancel={() => { if (!deleting) setDeleteCandidate(null) }}
        onConfirm={() => void confirmDelete()}
      >
        “{deleteCandidate?.title}” and its saved answers are removed from this machine. This cannot be undone.
      </ConfirmDialog>
      <ConfirmDialog
        open={confirmClear}
        title={sessions.length === 1 ? 'Delete the saved conversation?' : `Delete all ${sessions.length} saved conversations?`}
        confirmLabel="Delete all"
        danger
        busy={clearing}
        onCancel={() => { if (!clearing) setConfirmClear(false) }}
        onConfirm={() => void confirmClearAll()}
      >
        Every saved conversation and its answers are removed from this machine, including the one that is open.
        This cannot be undone.
      </ConfirmDialog>
    </div>
  )
}
