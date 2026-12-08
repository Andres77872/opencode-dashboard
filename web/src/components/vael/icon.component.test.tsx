import { render } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import { Icon } from './icon'

describe('Icon', () => {
  // A click is only dispatched when the element that received mousedown is
  // still in the document at mouseup. An icon that re-parsed its paths on
  // every render replaced that element whenever its parent re-rendered in
  // between — a press on the icon's stroke then did nothing.
  it('keeps its path nodes across re-renders', () => {
    const { container, rerender } = render(<Icon name="clock" />)
    const before = Array.from(container.querySelectorAll('svg > *'))
    expect(before.length).toBeGreaterThan(0)

    rerender(<Icon name="clock" size={20} />)
    const after = Array.from(container.querySelectorAll('svg > *'))
    expect(after).toHaveLength(before.length)
    after.forEach((node, index) => expect(node).toBe(before[index]))
  })

  it('draws the new paths when the icon itself changes', () => {
    const { container, rerender } = render(<Icon name="clock" />)
    const clock = container.querySelector('svg')?.innerHTML
    rerender(<Icon name="trash" />)
    expect(container.querySelector('svg')?.innerHTML).not.toBe(clock)
  })
})
