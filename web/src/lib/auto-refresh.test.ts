import assert from 'node:assert/strict'
import test from 'node:test'
import { AUTO_REFRESH_INTERVAL_MS, shouldAutoRefresh } from './auto-refresh.ts'

const DUE = { enabled: true, visible: true, busy: false, held: false, modalOpen: false, sinceLastRefreshMs: AUTO_REFRESH_INTERVAL_MS }

test('an open page refreshes once a minute', () => {
  assert.equal(shouldAutoRefresh(DUE), true)
  assert.equal(shouldAutoRefresh({ ...DUE, sinceLastRefreshMs: AUTO_REFRESH_INTERVAL_MS - 1 }), false)
})

test('nothing refreshes behind the reader, over a running load, or once turned off', () => {
  assert.equal(shouldAutoRefresh({ ...DUE, enabled: false }), false)
  assert.equal(shouldAutoRefresh({ ...DUE, visible: false }), false)
  assert.equal(shouldAutoRefresh({ ...DUE, busy: true }), false)
  assert.equal(shouldAutoRefresh({ ...DUE, held: true }), false)
  assert.equal(shouldAutoRefresh({ ...DUE, modalOpen: true }), false)
})
