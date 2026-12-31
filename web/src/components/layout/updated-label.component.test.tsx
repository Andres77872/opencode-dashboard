import { act, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { DashboardProvider } from './dashboard-provider'
import type { DashboardContextValue } from './dashboard-context'
import { UpdatedLabel } from './updated-label'

beforeEach(() => vi.useFakeTimers())
afterEach(() => vi.useRealTimers())

it('keeps counting while the page stays open', () => {
  const value = { lastUpdatedAt: new Date() } as DashboardContextValue
  render(<DashboardProvider value={value}><UpdatedLabel /></DashboardProvider>)
  expect(screen.getByText('just now')).toBeTruthy()
  act(() => vi.advanceTimersByTime(50_000))
  expect(screen.getByText('50s ago')).toBeTruthy()
  act(() => vi.advanceTimersByTime(250_000))
  expect(screen.getByText('5m ago')).toBeTruthy()
})
