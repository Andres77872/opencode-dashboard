/* The periodic refresh of an open page. The TUI reloads on the same interval
   (autoRefreshInterval in internal/tui/model.go). */

export const AUTO_REFRESH_INTERVAL_MS = 60_000

/** How often the timer looks at whether a refresh is due. Shorter than the
    interval so a refresh held back by an open drawer runs soon after it closes. */
export const AUTO_REFRESH_CHECK_MS = 5_000

export interface AutoRefreshState {
  enabled: boolean
  visible: boolean
  /** A request is still running; never stack a load on a load. */
  busy: boolean
  /** Something asked for the page to stay as it is: a sync, a long session, the Config forms. */
  held: boolean
  /** A drawer or dialog is open over the rows a refresh would move. */
  modalOpen: boolean
  sinceLastRefreshMs: number
}

export function shouldAutoRefresh(state: AutoRefreshState): boolean {
  return state.enabled
    && state.visible
    && !state.busy
    && !state.held
    && !state.modalOpen
    && state.sinceLastRefreshMs >= AUTO_REFRESH_INTERVAL_MS
}
