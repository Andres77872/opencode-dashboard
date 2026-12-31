import { fireEvent, render, screen } from '@testing-library/react'
import { expect, it } from 'vitest'
import type { CacheSyncStatus } from '../../types/api'
import { SyncLogList } from './cache-sync'

// Reduced from two live /cache responses during the same Claude Code batch.
// jsdom has no layout, so use the scroll extents measured in Chrome at 1280
// and 390 px. No service calls are involved in this component test.
it('follows Activity across updates and resizes unless the reader scrolls back', () => {
  const sync: CacheSyncStatus = {
    running: true, status: 'running', mode: 'incremental', target: 'startup',
    total: 5, completed: 1, current_source_id: 'claude_code', started_at_ms: 1798720346956,
    logs: [{ time_ms: 1798720417828, level: 'info', source_id: 'claude_code', message: 'Claude Code · 19.14 GB read · 56,312 messages · 96,589 tool calls' }],
  }
  const { rerender } = render(<SyncLogList sync={sync} />)
  const log = screen.getByRole('log', { name: 'Sync activity' })
  expect(screen.getByText(/Live · Startup/)).toBeTruthy()
  let maxScroll = 161
  let top = maxScroll
  Object.defineProperties(log, {
    clientHeight: { value: 148 },
    scrollHeight: { get: () => maxScroll + log.clientHeight },
    scrollTop: { get: () => top, set: (n: number) => { top = Math.min(n, maxScroll) } },
  })
  log.scrollTop = 0
  fireEvent.scroll(log)
  rerender(<SyncLogList sync={{ ...sync, logs: [
    { time_ms: 1798720419829, level: 'info', source_id: 'claude_code', message: 'Claude Code · 19.78 GB read · 56,312 messages · 96,589 tool calls' },
  ] }} />)
  expect(log.textContent).toContain('19.78 GB')
  expect(log.scrollTop).toBe(0)
  fireEvent.click(screen.getByRole('button', { name: /Latest/ }))
  expect(log.scrollTop).toBe(161)
  maxScroll = 193
  fireEvent(window, new Event('resize'))
  expect(log.scrollTop).toBe(193)
})
