/*
  The analytics assistant: a launcher in the top bar and a panel that either
  docks beside the page or floats above it.

  This file wires the pieces together and owns the two things that must
  outlive any one of them — the UI preferences and the conversation. The panel
  can be closed, docked, floated or switched to the saved-conversations list
  while an answer streams, and none of that interrupts it.
*/
import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  useSyncExternalStore,
} from 'react'
import { createPortal } from 'react-dom'
import { useLocation, useNavigate } from 'react-router-dom'
import { useEscapeKey, useFocusTrap } from '../vael/overlay'
import { useDashboardContext } from '../layout/dashboard-context'
import { ROUTE_META } from '../layout/nav-items'
import { AssistantModelPicker } from '../config/assistant-model-picker'
import { putAssistantSelection } from '../../lib/api'
import {
  applyAssistantSelection,
  notifyAssistantSelectionChanged,
  reloadAssistantProviders,
  useAssistantProviders,
} from '../../lib/assistant-providers-store'
import {
  ASSISTANT_DOCK_DEFAULT_WIDTH,
  ASSISTANT_DOCK_PAGE_MIN,
  clampDockedWidth,
  readAssistantPreferences,
  writeAssistantPreferences,
  type AssistantMode,
  type AssistantPreferences,
  type AssistantResizeEdge,
} from '../../lib/assistant-position'
import { ASSISTANT_LAUNCHER_SLOT_ID } from '../../lib/assistant-launcher'
import { useMediaQuery } from '../../lib/use-media-query'
import { usePeriodState } from '../../lib/use-period-state'
import { periodTriggerLabel } from '../../lib/period-label'
import { buildAssistantTimeContext } from '../../lib/assistant-context'
import { conversationToMarkdown } from '../../lib/assistant-transcript'
import { usageSummary } from '../../lib/assistant-activity'
import { AssistantGlyph } from './assistant-glyph'
import { AssistantHeader } from './assistant-header'
import { AssistantDisclosure } from './assistant-disclosure'
import { AssistantWelcome } from './assistant-welcome'
import { AssistantMessages } from './assistant-messages'
import { AssistantComposer } from './assistant-composer'
import { AssistantHistory } from './assistant-history'
import { useAssistantStatus } from './use-assistant-status'
import { useAssistantConversation } from './use-assistant-conversation'
import { useAssistantSessions } from './use-assistant-sessions'
import { useDockResize, useFloatingFrame } from './use-floating-frame'
import type { AssistantRequestContext } from '../../types/assistant'

const PANEL_ID = 'analytics-assistant-panel'
const ASSISTANT_ROUTES = new Set([
  '/overview', '/daily', '/models', '/tools', '/projects', '/sessions', '/config',
])
const RESIZE_EDGES: readonly AssistantResizeEdge[] = ['n', 's', 'e', 'w', 'ne', 'nw', 'se', 'sw']

// Below this the page cannot give up a column, so the panel floats. From
// AUTO_DOCK up there is room for both, and docking is the default.
const CAN_DOCK_QUERY = '(min-width: 1100px)'
const AUTO_DOCK_QUERY = '(min-width: 1440px)'
const PHONE_QUERY = '(max-width: 640px)'
// The navigation rail joins the row at the same breakpoint the sidebar uses.
const RAIL_QUERY = '(min-width: 1280px)'
const RAIL_WIDTH = 232

function safeTimezone(): string | undefined {
  try {
    return Intl.DateTimeFormat().resolvedOptions().timeZone || undefined
  } catch {
    return undefined
  }
}

function routeHint(pathname: string): string | undefined {
  const normalized = pathname.length > 1 ? pathname.replace(/\/+$/, '') : pathname
  return ASSISTANT_ROUTES.has(normalized) ? normalized : undefined
}

function subscribeToNothing() {
  return () => {}
}

function subscribeToViewportWidth(onChange: () => void) {
  window.addEventListener('resize', onChange)
  return () => window.removeEventListener('resize', onChange)
}

export function AnalyticsAssistant() {
  const location = useLocation()
  const navigate = useNavigate()
  const periodState = usePeriodState()
  const { selectedSourceId, selectedSourceInfo } = useDashboardContext()
  const { status, refreshStatus } = useAssistantStatus()
  // Shared with the Config section: one request serves both, and a model
  // switched in either place shows up in the other.
  const { data: providerData } = useAssistantProviders()
  const [preferences, setPreferences] = useState<AssistantPreferences>(() => readAssistantPreferences())
  const [historyOpen, setHistoryOpen] = useState(false)
  const [historyOpenError, setHistoryOpenError] = useState<string | null>(null)
  const [renaming, setRenaming] = useState(false)
  const [notice, setNotice] = useState<string | null>(null)
  const [switchingModel, setSwitchingModel] = useState(false)
  const [unread, setUnread] = useState(false)
  const [focusInside, setFocusInside] = useState(false)
  const panelRef = useRef<HTMLElement>(null)
  const launcherRef = useRef<HTMLButtonElement>(null)
  const acceptRef = useRef<HTMLButtonElement>(null)
  const inputRef = useRef<HTMLTextAreaElement>(null)
  // Focus follows the panel only when the person opened or closed it. A panel
  // that is simply still open after a reload must not take the keyboard.
  const focusPanelRef = useRef(false)
  const focusLauncherRef = useRef(false)
  const openRef = useRef(preferences.open)

  const phone = useMediaQuery(PHONE_QUERY)
  const canDock = useMediaQuery(CAN_DOCK_QUERY)
  const autoDock = useMediaQuery(AUTO_DOCK_QUERY)
  const railVisible = useMediaQuery(RAIL_QUERY)
  const viewportWidth = useSyncExternalStore(subscribeToViewportWidth, () => window.innerWidth, () => 0)
  // The top bar is mounted before this lazily loaded component, so its slot is
  // already in the document on the first render.
  const launcherSlot = useSyncExternalStore(
    subscribeToNothing,
    () => document.getElementById(ASSISTANT_LAUNCHER_SLOT_ID),
    () => null,
  )

  // Debounced because a drag or resize changes the preferences on every frame.
  const unsavedPreferencesRef = useRef<AssistantPreferences | null>(null)
  useEffect(() => {
    unsavedPreferencesRef.current = preferences
    const timer = window.setTimeout(() => {
      unsavedPreferencesRef.current = null
      writeAssistantPreferences(preferences)
    }, 120)
    return () => window.clearTimeout(timer)
  }, [preferences])
  // A reload inside that window must not lose the change it is waiting to store.
  useEffect(() => {
    const flush = () => {
      const unsaved = unsavedPreferencesRef.current
      if (!unsaved) return
      unsavedPreferencesRef.current = null
      writeAssistantPreferences(unsaved)
    }
    window.addEventListener('pagehide', flush)
    return () => window.removeEventListener('pagehide', flush)
  }, [])

  const timeContext = useMemo(() => buildAssistantTimeContext(periodState), [periodState])
  const route = routeHint(location.pathname)
  const context = useMemo<AssistantRequestContext>(() => ({
    route,
    source: route === '/overview' ? undefined : selectedSourceId,
    ...timeContext.context,
    timezone: safeTimezone(),
  }), [route, selectedSourceId, timeContext.context])
  // Says in the panel what the request above says on the wire.
  const contextLabel = [
    route ? ROUTE_META[route]?.title ?? 'Dashboard' : 'Dashboard',
    route === '/overview' ? 'All sources' : selectedSourceInfo?.label ?? selectedSourceId,
    periodTriggerLabel(periodState),
  ].join(' · ')

  const consentAccepted = status !== null
    && preferences.privacyAcceptedVersion === status.consent_version
    && preferences.privacyAcceptedConsentToken === (status.consent_token ?? null)
  const sessionsPersisted = status?.sessions_persisted === true

  const refreshProviderState = useCallback(() => {
    void Promise.all([refreshStatus(), reloadAssistantProviders()]).catch(() => undefined)
  }, [refreshStatus])

  const conversation = useAssistantConversation({
    status,
    consentAccepted,
    context,
    blockedReason: timeContext.error,
    onSelectionConflict: refreshProviderState,
    onAnswerComplete: () => {
      if (!openRef.current) setUnread(true)
    },
    onSessionChange: (id) => {
      setRenaming(false)
      setPreferences((current) => current.sessionId === id ? current : { ...current, sessionId: id })
    },
  })
  const { messages, session, sending } = conversation

  const sessionStore = useAssistantSessions({
    onRenamed: (id, title) => {
      conversation.syncTitle(id, title)
      conversation.announce(`Conversation renamed to ${title}.`)
    },
    onDeleted: (id) => {
      conversation.forget(id)
      conversation.announce(id === null ? 'All saved conversations were deleted.' : 'Conversation deleted.')
    },
  })

  // ---- Layout ---------------------------------------------------------------

  const available = status?.available === true
  const panelVisible = available && preferences.open
  const mode: AssistantMode = canDock && (preferences.mode === 'docked' || (preferences.mode === null && autoDock))
    ? 'docked'
    : 'floating'
  const layout = phone ? 'sheet' : mode
  const docked = panelVisible && layout === 'docked'
  const dockReserve = ASSISTANT_DOCK_PAGE_MIN + (railVisible ? RAIL_WIDTH : 0)
  const dockedWidth = clampDockedWidth(
    preferences.dockedWidth ?? ASSISTANT_DOCK_DEFAULT_WIDTH,
    viewportWidth,
    dockReserve,
  )

  const frame = useFloatingFrame(panelVisible && layout === 'floating', panelRef, setPreferences)
  const dock = useDockResize(dockedWidth, dockReserve, setPreferences)

  // Docked, the panel is fixed to the viewport edge and the shell gives up the
  // same width, so the page reflows beside it instead of sitting underneath.
  useLayoutEffect(() => {
    if (!docked) return
    const root = document.documentElement
    root.style.setProperty('--assistant-dock-width', `${dockedWidth}px`)
    return () => {
      root.style.removeProperty('--assistant-dock-width')
    }
  }, [docked, dockedWidth])

  // ---- Opening, closing, focus ---------------------------------------------

  useEffect(() => {
    openRef.current = preferences.open
  }, [preferences.open])

  const openAssistant = useCallback(() => {
    focusPanelRef.current = true
    setUnread(false)
    setPreferences((current) => ({ ...current, open: true }))
  }, [])

  // Closing only puts the panel away. An answer in flight keeps streaming and
  // the launcher reports it, so asking and then looking at the page is safe.
  const closeAssistant = useCallback(() => {
    focusLauncherRef.current = true
    setHistoryOpen(false)
    setRenaming(false)
    // The panel unmounts with focus still in it, so no blur reports the loss.
    setFocusInside(false)
    setPreferences((current) => ({ ...current, open: false }))
  }, [])

  /** Puts the keyboard where the conversation continues. */
  const focusConversation = useCallback(() => {
    // preventScroll: the disclosure opens at its top, not scrolled to its
    // buttons because one of them took focus.
    const options = { preventScroll: true }
    // On a phone the sheet itself takes focus: focusing the composer would
    // raise the on-screen keyboard over what was just opened.
    if (layout === 'sheet') panelRef.current?.focus(options)
    else if (consentAccepted) inputRef.current?.focus(options)
    else acceptRef.current?.focus(options)
  }, [consentAccepted, layout])

  useEffect(() => {
    if (!panelVisible) {
      if (!focusLauncherRef.current) return
      focusLauncherRef.current = false
      const frameID = window.requestAnimationFrame(() => launcherRef.current?.focus())
      return () => window.cancelAnimationFrame(frameID)
    }
    if (!focusPanelRef.current) return
    focusPanelRef.current = false
    const frameID = window.requestAnimationFrame(focusConversation)
    return () => window.cancelAnimationFrame(frameID)
  }, [focusConversation, panelVisible])

  // Leaving the saved-conversations view removes the control that was used to
  // leave it (a row, the back button, the search field), and focus with it.
  const historyWasOpenRef = useRef(false)
  useEffect(() => {
    const left = historyWasOpenRef.current && !historyOpen
    historyWasOpenRef.current = historyOpen
    if (!left || !panelVisible) return
    // The header's own toggle is still there and keeps the focus it has.
    if (document.activeElement && document.activeElement !== document.body) return
    focusConversation()
  }, [focusConversation, historyOpen, panelVisible])

  // A phone sheet covers the whole page, so it is modal: focus moves into it
  // and Tab stays there instead of walking the page hidden underneath.
  useFocusTrap(panelVisible && layout === 'sheet', panelRef)

  // Escape puts a floating panel away, and only while it holds focus and
  // nothing is open above it. A docked panel is part of the page layout, like
  // the navigation rail: Escape does not collapse it.
  useEscapeKey(panelVisible && layout !== 'docked' && focusInside && !historyOpen, closeAssistant)
  useEscapeKey(panelVisible && focusInside && historyOpen, () => setHistoryOpen(false))

  // ---- Saved conversations --------------------------------------------------

  // Reopen the conversation that was on screen before a reload. Attempted once
  // per page load, and only when there is nothing on screen to replace.
  const restoreAttemptedRef = useRef(false)
  const storedSessionId = preferences.sessionId
  const { loadSession } = conversation
  useEffect(() => {
    if (restoreAttemptedRef.current || !available || !consentAccepted) return
    restoreAttemptedRef.current = true
    if (!sessionsPersisted || !storedSessionId || messages.length > 0) return
    void loadSession(storedSessionId).then((result) => {
      // Deleted from another tab, or the history was cleared: forget it.
      if (result !== 'missing') return
      setPreferences((current) => current.sessionId === storedSessionId ? { ...current, sessionId: null } : current)
    })
  }, [available, consentAccepted, loadSession, messages.length, sessionsPersisted, storedSessionId])

  const { refresh: refreshSessions } = sessionStore
  const toggleHistory = useCallback(() => {
    setRenaming(false)
    setHistoryOpenError(null)
    setHistoryOpen((open) => {
      if (!open) refreshSessions()
      return !open
    })
  }, [refreshSessions])

  const openSavedSession = useCallback((id: string) => {
    if (id === session.id) {
      setHistoryOpen(false)
      return
    }
    setHistoryOpenError(null)
    void loadSession(id).then((result) => {
      if (result === 'loaded') {
        setHistoryOpen(false)
      } else if (result === 'missing') {
        setHistoryOpenError('That conversation no longer exists.')
        refreshSessions()
      } else if (result === 'failed') {
        setHistoryOpenError('The conversation could not be opened. Try again.')
      }
    })
  }, [loadSession, refreshSessions, session.id])

  const { reset: resetConversation } = conversation
  const startNewChat = useCallback(() => {
    resetConversation()
    setHistoryOpen(false)
    setNotice(null)
    window.requestAnimationFrame(() => inputRef.current?.focus({ preventScroll: true }))
  }, [resetConversation])

  // ---- Model ---------------------------------------------------------------

  const providers = providerData?.providers
  const providerName = useCallback((id: string) => (
    providers?.find((provider) => provider.id === id)?.name ?? id
  ), [providers])

  const changeModel = useCallback((providerId: string, modelId: string) => {
    setSwitchingModel(true)
    setNotice(null)
    putAssistantSelection(providerId, modelId)
      .then((selection) => {
        // The shared catalog carries the new selection to Config; the event
        // refreshes this panel's own status.
        applyAssistantSelection(selection)
        notifyAssistantSelectionChanged()
      })
      .catch((caught) => setNotice(caught instanceof Error ? caught.message : 'The model could not be changed.'))
      .finally(() => setSwitchingModel(false))
  }, [])

  if (!status || typeof document === 'undefined') return null

  // ---- Launcher -------------------------------------------------------------

  const launcherState = !available ? 'setup' : sending ? 'busy' : unread ? 'unread' : 'idle'
  const launcherLabel = !available
    ? 'Set up assistant'
    : sending && !panelVisible
      ? 'Analyzing…'
      : unread
        ? 'Answer ready'
        : 'Ask'
  const launcher = (
    <button
      ref={launcherRef}
      type="button"
      className={`analytics-assistant-launcher ${launcherState}${panelVisible ? ' open' : ''}${launcherSlot ? '' : ' detached'}`}
      aria-label={!available
        ? 'Set up the analytics assistant'
        : panelVisible
          ? 'Close the analytics assistant'
          : `Open the analytics assistant${sending ? ' (answering)' : unread ? ' (answer ready)' : ''}`}
      aria-controls={available ? PANEL_ID : undefined}
      aria-expanded={available ? panelVisible : undefined}
      title={!available ? status.reason || 'Choose a provider and model to turn the assistant on' : undefined}
      onClick={() => {
        if (!available) navigate('/config#assistant-providers')
        else if (panelVisible) closeAssistant()
        else openAssistant()
      }}
    >
      <AssistantGlyph size={15} plain />
      <span className="analytics-assistant-launcher-label">{launcherLabel}</span>
      {(launcherState === 'busy' || launcherState === 'unread') && (
        <span className="analytics-assistant-launcher-dot" aria-hidden="true" />
      )}
    </button>
  )

  // ---- Panel ---------------------------------------------------------------

  const floating = layout === 'floating'
  const panelStyle = floating
    ? {
        ...(preferences.position
          ? { left: preferences.position.x, top: preferences.position.y }
          : { right: 12, bottom: 12 }),
        // Undefined falls through to the stylesheet default until the panel
        // has actually been resized.
        width: preferences.size?.width,
        height: preferences.size?.height,
      }
    : layout === 'docked'
      ? { width: dockedWidth }
      : undefined

  const panel = panelVisible ? (
    <section
      ref={panelRef}
      id={PANEL_ID}
      className={[
        'analytics-assistant-panel',
        layout,
        frame.dragging ? 'dragging' : '',
        frame.resizing || dock.resizing ? 'resizing' : '',
      ].filter(Boolean).join(' ')}
      style={panelStyle}
      // Docked it is a region of the page, floating a non-modal dialog, and the
      // phone sheet a modal one.
      role={layout === 'docked' ? 'complementary' : 'dialog'}
      aria-modal={layout === 'docked' ? undefined : layout === 'sheet' ? 'true' : 'false'}
      tabIndex={layout === 'sheet' ? -1 : undefined}
      aria-labelledby={`${PANEL_ID}-title`}
      onFocus={() => setFocusInside(true)}
      onBlur={(event) => {
        if (!event.currentTarget.contains(event.relatedTarget)) setFocusInside(false)
      }}
    >
      {floating && RESIZE_EDGES.map((edge) => (
        <div key={edge} className={`analytics-assistant-resize ${edge}`} aria-hidden="true" {...frame.resizeHandlers(edge)} />
      ))}
      {layout === 'docked' && (
        <div
          className="analytics-assistant-dock-resize"
          role="separator"
          aria-orientation="vertical"
          aria-label="Resize the assistant"
          aria-valuenow={dockedWidth}
          aria-valuemin={clampDockedWidth(0, viewportWidth, dockReserve)}
          aria-valuemax={clampDockedWidth(Number.MAX_SAFE_INTEGER, viewportWidth, dockReserve)}
          tabIndex={0}
          title="Drag to resize"
          {...dock.handlers}
        />
      )}

      <AssistantHeader
        titleId={`${PANEL_ID}-title`}
        sessionTitle={session.title}
        usage={usageSummary(session.usage)}
        mode={phone ? null : mode}
        canDock={canDock}
        onToggleMode={() => setPreferences((current) => ({ ...current, mode: mode === 'docked' ? 'floating' : 'docked' }))}
        hasMessages={messages.length > 0}
        onNewChat={startNewChat}
        historyAvailable={consentAccepted && sessionsPersisted}
        historyOpen={historyOpen}
        onToggleHistory={toggleHistory}
        transcript={() => conversationToMarkdown(messages)}
        renaming={renaming}
        onStartRename={session.id && sessionsPersisted && !historyOpen ? () => setRenaming(true) : undefined}
        onRename={(title) => session.id ? sessionStore.rename(session.id, title) : Promise.resolve(null)}
        onCancelRename={() => setRenaming(false)}
        onResetPosition={floating ? frame.resetPosition : undefined}
        onOpenSettings={() => navigate('/config#assistant-providers')}
        onClose={closeAssistant}
        dragHandlers={floating ? frame.dragHandlers : undefined}
      />

      {!consentAccepted ? (
        <AssistantDisclosure
          status={status}
          providerName={providerName(status.provider)}
          acceptRef={acceptRef}
          onAccept={() => {
            focusPanelRef.current = true
            setPreferences((current) => ({
              ...current,
              privacyAcceptedVersion: status.consent_version,
              privacyAcceptedConsentToken: status.consent_token ?? null,
            }))
          }}
          onCancel={closeAssistant}
        />
      ) : historyOpen ? (
        <AssistantHistory
          store={sessionStore}
          activeSessionId={session.id}
          opening={conversation.loadingSession}
          openError={historyOpenError}
          onSelect={openSavedSession}
          onClose={() => setHistoryOpen(false)}
        />
      ) : (
        <>
          <AssistantMessages
            messages={messages}
            sending={sending}
            loading={conversation.loadingSession}
            providerName={providerName}
            onRetry={conversation.retry}
            onOpenSettings={() => navigate('/config#assistant-providers')}
            empty={(
              <AssistantWelcome
                status={status}
                contextLabel={contextLabel}
                disabled={timeContext.error !== null}
                onPrompt={(prompt) => void conversation.send(prompt)}
              />
            )}
          />
          <AssistantComposer
            draft={conversation.draft}
            onDraftChange={conversation.setDraft}
            onSubmit={() => void conversation.send(conversation.draft)}
            onStop={() => conversation.stop()}
            sending={sending}
            blockedReason={timeContext.error}
            notice={notice}
            onDismissNotice={() => setNotice(null)}
            inputRef={inputRef}
            contextLabel={contextLabel}
            modelPicker={(
              <AssistantModelPicker
                compact
                providers={providers ?? []}
                selection={{ provider_id: status.provider, model_id: status.model }}
                onSelect={changeModel}
                // Switching mid-answer would attribute the answer to the wrong model.
                disabled={sending}
                busy={switchingModel}
                label="Model that answers"
              />
            )}
          />
        </>
      )}

      {/* Progress and results for assistive technology. The transcript itself
          is aria-live="off": announcing every streamed token would be noise. */}
      <div className="analytics-assistant-sr-only" role="status" aria-live="polite" aria-atomic="true">
        {conversation.completedAnnouncement || conversation.liveMessage}
      </div>
    </section>
  ) : null

  return (
    <>
      {createPortal(launcher, launcherSlot ?? document.body)}
      {panel && createPortal(panel, document.body)}
    </>
  )
}
