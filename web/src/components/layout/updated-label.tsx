/* "2m ago" for the data on screen. It ticks on its own: rendered once, it kept
   saying "just now" for as long as the page stayed open. */
import { useDashboardContext } from './dashboard-context'
import { formatRelativeTime } from '../../lib/format'
import { useNow } from '../../lib/use-now'

const TICK_MS = 10_000

export function UpdatedLabel() {
  const { lastUpdatedAt } = useDashboardContext()
  const now = useNow(TICK_MS)
  return <>{formatRelativeTime(lastUpdatedAt, now)}</>
}
