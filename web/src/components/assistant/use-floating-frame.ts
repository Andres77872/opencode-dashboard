import {
  useCallback,
  useLayoutEffect,
  useRef,
  useState,
  type Dispatch,
  type KeyboardEvent as ReactKeyboardEvent,
  type PointerEvent as ReactPointerEvent,
  type RefObject,
  type SetStateAction,
} from 'react'
import {
  clampAssistantPosition,
  clampAssistantSize,
  clampDockedWidth,
  defaultAssistantPosition,
  resizeAssistantFrame,
  type AssistantFrame,
  type AssistantPosition,
  type AssistantPreferences,
  type AssistantResizeEdge,
  type AssistantViewport,
} from '../../lib/assistant-position'

interface DragState {
  pointerId: number
  startX: number
  startY: number
  origin: AssistantPosition
}

interface ResizeState {
  pointerId: number
  edge: AssistantResizeEdge
  startX: number
  startY: number
  origin: AssistantFrame
}

type SetPreferences = Dispatch<SetStateAction<AssistantPreferences>>

const INTERACTIVE = 'button, a, input, select, textarea, [role="menu"], [role="listbox"]'

export function currentViewport(): AssistantViewport {
  const visual = window.visualViewport
  return visual
    ? { width: visual.width, height: visual.height, left: visual.offsetLeft, top: visual.offsetTop }
    : { width: window.innerWidth, height: window.innerHeight }
}

function samePosition(left: AssistantPosition | null, right: AssistantPosition): boolean {
  return left?.x === right.x && left.y === right.y
}

/**
 * Dragging, edge-resizing and keyboard-nudging of the floating panel, plus the
 * placement pass that keeps a stored frame inside whatever viewport it is
 * reopened in. `active` is false while the panel is docked, shown as a phone
 * sheet, or closed — the stored frame is then left untouched for later.
 */
export function useFloatingFrame(
  active: boolean,
  panelRef: RefObject<HTMLElement | null>,
  setPreferences: SetPreferences,
) {
  const [dragging, setDragging] = useState(false)
  const [resizing, setResizing] = useState(false)
  const dragRef = useRef<DragState | null>(null)
  const resizeRef = useRef<ResizeState | null>(null)

  const clampToPanel = useCallback((position: AssistantPosition): AssistantPosition => {
    const element = panelRef.current
    if (!element) return position
    const rect = element.getBoundingClientRect()
    return clampAssistantPosition(position, { width: rect.width, height: rect.height }, currentViewport())
  }, [panelRef])

  // The panel only exists once it is shown, so placement re-runs then. Without
  // that a position saved on a wider screen is never re-clamped and the panel
  // stays parked off-viewport.
  useLayoutEffect(() => {
    if (!active) return
    const element = panelRef.current
    if (!element) return

    const place = () => {
      // A live resize already produces a clamped frame, and the ResizeObserver
      // below fires on every one of its frames. Re-clamping from here would
      // fight the gesture it is observing.
      if (resizeRef.current) return
      const rect = element.getBoundingClientRect()
      const viewport = currentViewport()
      setPreferences((current) => {
        const desired = current.position ?? defaultAssistantPosition(
          { width: rect.width, height: rect.height },
          viewport,
        )
        const next = clampAssistantPosition(desired, { width: rect.width, height: rect.height }, viewport)
        const size = current.size ? clampAssistantSize(current.size, viewport) : null
        const sizeChanged = size !== null && current.size !== null
          && (size.width !== current.size.width || size.height !== current.size.height)
        if (samePosition(current.position, next) && !sizeChanged) return current
        return { ...current, position: next, size }
      })
    }

    const frame = window.requestAnimationFrame(place)
    const resizeObserver = typeof ResizeObserver === 'undefined' ? null : new ResizeObserver(place)
    resizeObserver?.observe(element)
    window.addEventListener('resize', place)
    window.visualViewport?.addEventListener('resize', place)
    window.visualViewport?.addEventListener('scroll', place)

    return () => {
      window.cancelAnimationFrame(frame)
      resizeObserver?.disconnect()
      window.removeEventListener('resize', place)
      window.visualViewport?.removeEventListener('resize', place)
      window.visualViewport?.removeEventListener('scroll', place)
    }
  }, [active, panelRef, setPreferences])

  const beginDrag = useCallback((event: ReactPointerEvent<HTMLElement>) => {
    if (!active || event.button !== 0 || (event.target as Element).closest(INTERACTIVE)) return
    const element = panelRef.current
    if (!element) return
    const rect = element.getBoundingClientRect()
    dragRef.current = {
      pointerId: event.pointerId,
      startX: event.clientX,
      startY: event.clientY,
      origin: { x: rect.left, y: rect.top },
    }
    event.currentTarget.setPointerCapture(event.pointerId)
    event.preventDefault()
    setDragging(true)
  }, [active, panelRef])

  const moveDrag = useCallback((event: ReactPointerEvent<HTMLElement>) => {
    const drag = dragRef.current
    if (!drag || drag.pointerId !== event.pointerId) return
    const next = clampToPanel({
      x: drag.origin.x + event.clientX - drag.startX,
      y: drag.origin.y + event.clientY - drag.startY,
    })
    setPreferences((current) => samePosition(current.position, next) ? current : { ...current, position: next })
  }, [clampToPanel, setPreferences])

  const endDrag = useCallback((event: ReactPointerEvent<HTMLElement>) => {
    const drag = dragRef.current
    if (!drag || drag.pointerId !== event.pointerId) return
    if (event.currentTarget.hasPointerCapture(event.pointerId)) {
      event.currentTarget.releasePointerCapture(event.pointerId)
    }
    dragRef.current = null
    setDragging(false)
  }, [])

  // The origin frame is read from the live rect rather than from preferences, so
  // the first resize works while the size is still the stylesheet default.
  const beginResize = useCallback((edge: AssistantResizeEdge) => (event: ReactPointerEvent<HTMLElement>) => {
    if (!active || event.button !== 0) return
    const element = panelRef.current
    if (!element) return
    const rect = element.getBoundingClientRect()
    resizeRef.current = {
      pointerId: event.pointerId,
      edge,
      startX: event.clientX,
      startY: event.clientY,
      origin: {
        position: { x: rect.left, y: rect.top },
        size: { width: rect.width, height: rect.height },
      },
    }
    event.currentTarget.setPointerCapture(event.pointerId)
    event.preventDefault()
    event.stopPropagation()
    setResizing(true)
  }, [active, panelRef])

  const moveResize = useCallback((event: ReactPointerEvent<HTMLElement>) => {
    const resize = resizeRef.current
    if (!resize || resize.pointerId !== event.pointerId) return
    const frame = resizeAssistantFrame(
      resize.edge,
      resize.origin,
      { x: event.clientX - resize.startX, y: event.clientY - resize.startY },
      currentViewport(),
    )
    setPreferences((current) => ({ ...current, position: frame.position, size: frame.size }))
  }, [setPreferences])

  const endResize = useCallback((event: ReactPointerEvent<HTMLElement>) => {
    const resize = resizeRef.current
    if (!resize || resize.pointerId !== event.pointerId) return
    if (event.currentTarget.hasPointerCapture(event.pointerId)) {
      event.currentTarget.releasePointerCapture(event.pointerId)
    }
    resizeRef.current = null
    setResizing(false)
  }, [])

  /** Arrow keys move the panel when its header itself (not a control in it) has focus. */
  const moveWithKeyboard = useCallback((event: ReactKeyboardEvent<HTMLElement>) => {
    if (!active || event.target !== event.currentTarget) return
    const directions: Record<string, AssistantPosition> = {
      ArrowLeft: { x: -1, y: 0 },
      ArrowRight: { x: 1, y: 0 },
      ArrowUp: { x: 0, y: -1 },
      ArrowDown: { x: 0, y: 1 },
    }
    const direction = directions[event.key]
    if (!direction) return
    const rect = panelRef.current?.getBoundingClientRect()
    if (!rect) return
    const distance = event.shiftKey ? 4 : 16
    const next = clampToPanel({
      x: rect.left + direction.x * distance,
      y: rect.top + direction.y * distance,
    })
    event.preventDefault()
    setPreferences((current) => ({ ...current, position: next }))
  }, [active, clampToPanel, panelRef, setPreferences])

  const resetPosition = useCallback(() => {
    const element = panelRef.current
    if (!element) return
    const rect = element.getBoundingClientRect()
    const next = defaultAssistantPosition({ width: rect.width, height: rect.height }, currentViewport())
    setPreferences((current) => ({ ...current, position: next }))
  }, [panelRef, setPreferences])

  return {
    dragging,
    resizing,
    dragHandlers: {
      onPointerDown: beginDrag,
      onPointerMove: moveDrag,
      onPointerUp: endDrag,
      onPointerCancel: endDrag,
      onKeyDown: moveWithKeyboard,
    },
    resizeHandlers: (edge: AssistantResizeEdge) => ({
      onPointerDown: beginResize(edge),
      onPointerMove: moveResize,
      onPointerUp: endResize,
      onPointerCancel: endResize,
    }),
    resetPosition,
  }
}

const DOCK_KEY_STEP = 24

/**
 * The docked panel's one adjustable dimension: its width, dragged from the
 * edge it shares with the page or stepped with the arrow keys from the
 * separator. `reserved` is what the rest of the shell needs to stay usable.
 */
export function useDockResize(
  width: number,
  reserved: number,
  setPreferences: SetPreferences,
) {
  const [resizing, setResizing] = useState(false)
  const pointerRef = useRef<number | null>(null)

  const apply = useCallback((next: number) => {
    const clamped = clampDockedWidth(next, window.innerWidth, reserved)
    setPreferences((current) => current.dockedWidth === clamped ? current : { ...current, dockedWidth: clamped })
  }, [reserved, setPreferences])

  const onPointerDown = useCallback((event: ReactPointerEvent<HTMLElement>) => {
    if (event.button !== 0) return
    pointerRef.current = event.pointerId
    event.currentTarget.setPointerCapture(event.pointerId)
    event.preventDefault()
    setResizing(true)
  }, [])

  const onPointerMove = useCallback((event: ReactPointerEvent<HTMLElement>) => {
    if (pointerRef.current !== event.pointerId) return
    // The panel is pinned to the right edge, so its width is simply the
    // distance from the pointer to that edge.
    apply(window.innerWidth - event.clientX)
  }, [apply])

  const onPointerEnd = useCallback((event: ReactPointerEvent<HTMLElement>) => {
    if (pointerRef.current !== event.pointerId) return
    if (event.currentTarget.hasPointerCapture(event.pointerId)) {
      event.currentTarget.releasePointerCapture(event.pointerId)
    }
    pointerRef.current = null
    setResizing(false)
  }, [])

  const onKeyDown = useCallback((event: ReactKeyboardEvent<HTMLElement>) => {
    // The separator sits on the panel's left edge: left grows it, right shrinks it.
    if (event.key === 'ArrowLeft') apply(width + DOCK_KEY_STEP)
    else if (event.key === 'ArrowRight') apply(width - DOCK_KEY_STEP)
    else if (event.key === 'Home') apply(0)
    else if (event.key === 'End') apply(Number.MAX_SAFE_INTEGER)
    else return
    event.preventDefault()
  }, [apply, width])

  return {
    resizing,
    handlers: {
      onPointerDown,
      onPointerMove,
      onPointerUp: onPointerEnd,
      onPointerCancel: onPointerEnd,
      onKeyDown,
    },
  }
}
