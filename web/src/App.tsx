import { lazy, useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Navigate, Route, Routes } from 'react-router-dom'
import { DashboardLayout } from './components/layout/dashboard-layout'
import { DashboardProvider } from './components/layout/dashboard-provider'
import { getSources, withBypassCache } from './lib/api'
import { AUTO_REFRESH_CHECK_MS, shouldAutoRefresh } from './lib/auto-refresh'
import { getStoredAutoRefresh, setStoredAutoRefresh } from './lib/persisted-prefs'
import { useSourceState } from './lib/use-source-state'
import type { SourceListResponse } from './types/api'

// Each view carries its own charts, tables and formatters, and a session only
// ever opens a few of them. Loading them per route keeps the initial bundle to
// the shell instead of every screen at once; DashboardLayout renders the
// Suspense boundary, so the chrome stays put while a view arrives.
const OverviewView = lazy(() => import('./views/overview-view').then((m) => ({ default: m.OverviewView })))
const DailyView = lazy(() => import('./views/daily-view').then((m) => ({ default: m.DailyView })))
const ModelsView = lazy(() => import('./views/models-view').then((m) => ({ default: m.ModelsView })))
const ToolsView = lazy(() => import('./views/tools-view').then((m) => ({ default: m.ToolsView })))
const ProjectsView = lazy(() => import('./views/projects-view').then((m) => ({ default: m.ProjectsView })))
const SessionsView = lazy(() => import('./views/sessions-view').then((m) => ({ default: m.SessionsView })))
const ConfigView = lazy(() => import('./views/config-view').then((m) => ({ default: m.ConfigView })))

function fallbackSourceMetadata(reason: string): SourceListResponse {
  return {
    default_source_id: 'opencode',
    startup_source_id: 'opencode',
    sources: [
      {
        id: 'opencode',
        label: 'OpenCode',
        kind: 'sqlite',
        available: true,
        default: true,
        selected: true,
        read_only: true,
        local_only: true,
        capabilities: [],
        diagnostics: {
          status: 'metadata-fallback',
          reason,
        },
      },
    ],
  }
}

// Coming back to the tab refreshes only when the data on screen is at least
// this old. Refreshing on every focus re-fetched every view each time the
// window was clicked.
const FOCUS_REFRESH_AFTER_MS = 60_000

function newerSourceMetadata(previous: SourceListResponse | null, next: SourceListResponse) {
  return previous && (previous.sources_revision ?? 0) > (next.sources_revision ?? 0) ? previous : next
}

function App() {
  const [lastUpdatedAt, setLastUpdatedAt] = useState<Date | null>(null)
  const [inFlight, setInFlight] = useState(0)
  // Two counters on purpose: `refreshTick` is the data generation every view
  // revalidates against, `sourcesTick` re-reads /sources. A source toggle
  // already returns fresh metadata, so it advances only the first.
  const [refreshTick, setRefreshTick] = useState(0)
  const [sourcesTick, setSourcesTick] = useState(0)
  const [sourceMetadata, setSourceMetadata] = useState<SourceListResponse | null>(null)
  const [sourceMetadataLoading, setSourceMetadataLoading] = useState(true)
  const [sourceMetadataError, setSourceMetadataError] = useState<string | null>(null)
  const lastRefreshAtRef = useRef(0)
  const [announceRefresh, setAnnounceRefresh] = useState(false)
  const [autoRefreshEnabled, setAutoRefreshEnabled] = useState(getStoredAutoRefresh)
  const autoRefreshHoldsRef = useRef(0)

  useEffect(() => {
    const controller = new AbortController()

    async function loadSources() {
      try {
        const next = await withBypassCache(() => getSources(controller.signal))
        if (controller.signal.aborted) return
        setSourceMetadata(previous => newerSourceMetadata(previous, next))
        setSourceMetadataError(null)
      } catch (caught) {
        if (controller.signal.aborted) return
        const message = caught instanceof Error ? caught.message : 'Failed to load source metadata'
        setSourceMetadataError(message)
        setSourceMetadata(previous => previous ?? fallbackSourceMetadata(message))
      } finally {
        // Only the first load gates the views. Later reloads keep the known
        // sources on screen and swap them in place when the answer arrives.
        if (!controller.signal.aborted) setSourceMetadataLoading(false)
      }
    }

    void loadSources()

    return () => controller.abort()
  }, [sourcesTick])

  const refresh = useCallback((announce: boolean) => {
    lastRefreshAtRef.current = Date.now()
    setAnnounceRefresh(announce)
    setSourcesTick(value => value + 1)
    setRefreshTick(value => value + 1)
  }, [])
  const requestRefresh = useCallback(() => refresh(true), [refresh])

  const setAutoRefresh = useCallback((enabled: boolean) => {
    setStoredAutoRefresh(enabled)
    setAutoRefreshEnabled(enabled)
  }, [])

  const holdAutoRefresh = useCallback(() => {
    autoRefreshHoldsRef.current += 1
    let released = false
    return () => {
      if (released) return
      released = true
      autoRefreshHoldsRef.current -= 1
    }
  }, [])

  const trackRefresh = useCallback(() => {
    let released = false
    setInFlight(count => count + 1)
    return () => {
      if (released) return
      released = true
      setInFlight(count => Math.max(0, count - 1))
    }
  }, [])

  const updateSourceMetadata = useCallback((next: SourceListResponse) => {
    setSourceMetadata(previous => newerSourceMetadata(previous, next))
    setRefreshTick(value => value + 1)
  }, [])

  useEffect(() => {
    lastRefreshAtRef.current = Date.now()
    const refreshIfStale = () => {
      if (document.visibilityState !== 'visible') return
      if (Date.now() - lastRefreshAtRef.current < FOCUS_REFRESH_AFTER_MS) return
      refresh(false)
    }
    window.addEventListener('focus', refreshIfStale)
    document.addEventListener('visibilitychange', refreshIfStale)
    return () => {
      window.removeEventListener('focus', refreshIfStale)
      document.removeEventListener('visibilitychange', refreshIfStale)
    }
  }, [refresh])

  const sourceState = useSourceState(sourceMetadata)
  const isRefreshing = inFlight > 0

  // An open, visible page keeps itself current, like the TUI.
  const busyRef = useRef(false)
  useEffect(() => {
    busyRef.current = isRefreshing
  }, [isRefreshing])
  useEffect(() => {
    if (!autoRefreshEnabled) return
    const id = window.setInterval(() => {
      const due = shouldAutoRefresh({
        enabled: true,
        visible: document.visibilityState === 'visible',
        busy: busyRef.current,
        held: autoRefreshHoldsRef.current > 0,
        modalOpen: document.querySelector('[aria-modal="true"]') !== null,
        sinceLastRefreshMs: Date.now() - lastRefreshAtRef.current,
      })
      if (due) refresh(false)
    }, AUTO_REFRESH_CHECK_MS)
    return () => window.clearInterval(id)
  }, [autoRefreshEnabled, refresh])

  const autoRefresh = useMemo(
    () => ({ enabled: autoRefreshEnabled, setEnabled: setAutoRefresh, hold: holdAutoRefresh }),
    [autoRefreshEnabled, holdAutoRefresh, setAutoRefresh],
  )

  const contextValue = useMemo(
    () => ({
      lastUpdatedAt,
      isRefreshing,
      refreshNonce: refreshTick,
      requestRefresh,
      setLastUpdatedAt,
      trackRefresh,
      updateSourceMetadata,
      announceRefresh,
      autoRefresh,
      sourceMetadata,
      sourceMetadataLoading,
      sourceMetadataError,
      sources: sourceMetadata?.sources ?? [],
      ...sourceState,
    }),
    [announceRefresh, autoRefresh, isRefreshing, lastUpdatedAt, refreshTick, requestRefresh, sourceMetadata, sourceMetadataError, sourceMetadataLoading, sourceState, trackRefresh, updateSourceMetadata],
  )

  return (
    <DashboardProvider value={contextValue}>
      <Routes>
        <Route path="/" element={<DashboardLayout />}>
          <Route index element={<Navigate to="/overview" replace />} />
          <Route path="overview" element={<OverviewView />} />
          <Route path="daily" element={<DailyView />} />
          <Route path="models" element={<ModelsView />} />
          <Route path="tools" element={<ToolsView />} />
          <Route path="projects" element={<ProjectsView />} />
          <Route path="sessions" element={<SessionsView />} />
          <Route path="config" element={<ConfigView />} />
          <Route path="*" element={<Navigate to="/overview" replace />} />
        </Route>
      </Routes>
    </DashboardProvider>
  )
}

export default App
