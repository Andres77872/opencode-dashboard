import { useCallback, useEffect, useRef, useState } from 'react'
import {
  clearAssistantSessions,
  deleteAssistantSession,
  getAssistantSessions,
  renameAssistantSession,
} from '../../lib/api'
import type { AssistantChatSessionSummary } from '../../types/assistant'

interface SessionCallbacks {
  onRenamed: (id: string, title: string) => void
  /** null means every saved conversation was removed. */
  onDeleted: (id: string | null) => void
}

function messageOf(caught: unknown, fallback: string): string {
  return caught instanceof Error && caught.message ? caught.message : fallback
}

/**
 * The saved-conversations list and the three things that can be done to it:
 * rename one, delete one, clear all. Each mutation is reflected locally as soon
 * as the server confirms it, so the list never needs a full reload to be right.
 */
export function useAssistantSessions(callbacks: SessionCallbacks) {
  const [sessions, setSessions] = useState<AssistantChatSessionSummary[]>([])
  const [loading, setLoading] = useState(false)
  const [loaded, setLoaded] = useState(false)
  const [error, setError] = useState<string | null>(null)
  /** Rows with a rename or delete in flight; they are inert until it settles. */
  const [busyIds, setBusyIds] = useState<ReadonlySet<string>>(() => new Set())
  const [clearing, setClearing] = useState(false)

  const callbacksRef = useRef(callbacks)
  useEffect(() => {
    callbacksRef.current = callbacks
  })

  const listAbortRef = useRef<AbortController | null>(null)
  // Mutations get their own controllers: sharing the list's would let a refresh
  // cancel a delete, or a delete cancel a refresh.
  const mutationControllersRef = useRef(new Set<AbortController>())

  useEffect(() => {
    const mutations = mutationControllersRef.current
    return () => {
      listAbortRef.current?.abort()
      for (const controller of mutations) controller.abort()
    }
  }, [])

  const markBusy = useCallback((id: string, busy: boolean) => {
    setBusyIds((current) => {
      if (current.has(id) === busy) return current
      const next = new Set(current)
      if (busy) next.add(id)
      else next.delete(id)
      return next
    })
  }, [])

  const refresh = useCallback(() => {
    listAbortRef.current?.abort()
    const controller = new AbortController()
    listAbortRef.current = controller
    setLoading(true)
    setError(null)
    getAssistantSessions(controller.signal)
      .then((response) => {
        if (controller.signal.aborted) return
        setSessions(response.sessions ?? [])
        setLoaded(true)
        setLoading(false)
      })
      .catch((caught) => {
        if (controller.signal.aborted) return
        setError(messageOf(caught, 'Saved conversations are unavailable.'))
        setLoading(false)
      })
  }, [])

  /** Resolves to an error message, or null when the rename was stored. */
  const rename = useCallback(async (id: string, title: string): Promise<string | null> => {
    const controller = new AbortController()
    mutationControllersRef.current.add(controller)
    markBusy(id, true)
    try {
      const stored = await renameAssistantSession(id, title, controller.signal)
      if (controller.signal.aborted) return null
      // The server normalizes the title, so its answer is what gets shown.
      setSessions((current) => current.map((session) => (
        session.id === id ? { ...session, title: stored.title } : session
      )))
      callbacksRef.current.onRenamed(id, stored.title)
      return null
    } catch (caught) {
      if (controller.signal.aborted) return null
      return messageOf(caught, 'The conversation could not be renamed.')
    } finally {
      mutationControllersRef.current.delete(controller)
      if (!controller.signal.aborted) markBusy(id, false)
    }
  }, [markBusy])

  /** Resolves to whether the conversation is gone. */
  const remove = useCallback(async (id: string): Promise<boolean> => {
    const controller = new AbortController()
    mutationControllersRef.current.add(controller)
    markBusy(id, true)
    setError(null)
    try {
      await deleteAssistantSession(id, controller.signal)
      if (controller.signal.aborted) return false
      setSessions((current) => current.filter((session) => session.id !== id))
      callbacksRef.current.onDeleted(id)
      return true
    } catch (caught) {
      if (controller.signal.aborted) return false
      // Reported above the list rather than replacing it: one failed delete
      // must not hide every other saved conversation.
      setError(messageOf(caught, 'The conversation could not be deleted.'))
      return false
    } finally {
      mutationControllersRef.current.delete(controller)
      if (!controller.signal.aborted) markBusy(id, false)
    }
  }, [markBusy])

  /** Resolves to whether every saved conversation is gone. */
  const clearAll = useCallback(async (): Promise<boolean> => {
    const controller = new AbortController()
    mutationControllersRef.current.add(controller)
    setClearing(true)
    setError(null)
    try {
      await clearAssistantSessions(controller.signal)
      if (controller.signal.aborted) return false
      setSessions([])
      callbacksRef.current.onDeleted(null)
      return true
    } catch (caught) {
      if (controller.signal.aborted) return false
      setError(messageOf(caught, 'The saved conversations could not be deleted.'))
      return false
    } finally {
      mutationControllersRef.current.delete(controller)
      if (!controller.signal.aborted) setClearing(false)
    }
  }, [])

  return { sessions, loading, loaded, error, busyIds, clearing, refresh, rename, remove, clearAll }
}

export type AssistantSessions = ReturnType<typeof useAssistantSessions>
