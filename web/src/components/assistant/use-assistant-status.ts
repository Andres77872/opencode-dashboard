import { useCallback, useEffect, useState } from 'react'
import { getAssistantStatus } from '../../lib/api'
import { ASSISTANT_SELECTION_EVENT } from '../../lib/assistant-providers-store'
import type { AssistantStatusResponse } from '../../types/assistant'

// A provider that is still starting, or a key saved a moment ago, makes the
// first probe report "unavailable". Two spaced retries cover that without
// polling for the lifetime of the page.
const STATUS_RETRY_DELAYS_MS = [0, 10_000, 30_000] as const

/**
 * The assistant's server-side status: whether a model is selected and usable,
 * which one, and the consent text that goes with it.
 */
export function useAssistantStatus() {
  const [status, setStatus] = useState<AssistantStatusResponse | null>(null)

  useEffect(() => {
    let stopped = false
    let controller: AbortController | null = null
    let timer: number | undefined

    const scheduleProbe = (attempt: number) => {
      if (stopped || attempt >= STATUS_RETRY_DELAYS_MS.length) return
      const probe = () => {
        if (stopped) return
        controller = new AbortController()
        getAssistantStatus(controller.signal)
          .then((next) => {
            if (stopped || controller?.signal.aborted) return
            setStatus(next)
            if (!next.available) scheduleProbe(attempt + 1)
          })
          .catch(() => {
            if (!stopped && !controller?.signal.aborted) scheduleProbe(attempt + 1)
          })
      }
      const delay = STATUS_RETRY_DELAYS_MS[attempt]
      if (delay === 0) probe()
      else timer = window.setTimeout(probe, delay)
    }

    scheduleProbe(0)
    return () => {
      stopped = true
      controller?.abort()
      if (timer !== undefined) window.clearTimeout(timer)
    }
  }, [])

  const refreshStatus = useCallback(async () => {
    setStatus(await getAssistantStatus())
  }, [])

  // The provider catalog arrives through the shared store. This event says the
  // selection (or a provider behind it) changed, which the status — model,
  // availability, consent text — is derived from.
  useEffect(() => {
    const refresh = () => { void refreshStatus().catch(() => undefined) }
    window.addEventListener(ASSISTANT_SELECTION_EVENT, refresh)
    return () => window.removeEventListener(ASSISTANT_SELECTION_EVENT, refresh)
  }, [refreshStatus])

  return { status, refreshStatus }
}
