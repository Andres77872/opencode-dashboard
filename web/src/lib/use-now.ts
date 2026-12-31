import { useEffect, useState } from 'react'

/** The current time, re-read every `intervalMs`, for labels such as "2m ago" that go stale by themselves. */
export function useNow(intervalMs: number): number {
  const [now, setNow] = useState(() => Date.now())
  useEffect(() => {
    const id = window.setInterval(() => setNow(Date.now()), intervalMs)
    return () => window.clearInterval(id)
  }, [intervalMs])
  return now
}
