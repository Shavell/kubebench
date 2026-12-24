import { useCallback, useRef, type KeyboardEvent } from 'react'
import { uiZoom } from './zoom'
import './ResizeHandle.css'

/** How far an arrow key moves the handle, in CSS px. */
const KEY_STEP = 10

interface ResizeHandleProps {
  orientation: 'vertical' | 'horizontal'
  /** Called with the pointer delta since the last call, in CSS px; arrow keys report ±10. */
  onResize: (delta: number) => void
  /** Accessible name, e.g. "Resize sidebar". */
  label: string
  /** The size the handle controls, and its limits, in px. */
  value: number
  min: number
  max: number
}

/**
 * Invisible drag strip on a container edge. `vertical` = a vertical strip
 * resizing width (sidebar), `horizontal` = a horizontal strip resizing
 * height (bottom panel). Focusable as a separator: Left/Right (vertical)
 * or Up/Down (horizontal) move it like a drag would.
 */
export function ResizeHandle({ orientation, onResize, label, value, min, max }: ResizeHandleProps) {
  const startPos = useRef(0)

  const onPointerDown = useCallback(
    (e: React.PointerEvent<HTMLDivElement>) => {
      startPos.current = orientation === 'vertical' ? e.clientX : e.clientY
      const target = e.currentTarget
      target.setPointerCapture(e.pointerId)

      const onMove = (ev: PointerEvent) => {
        const pos = orientation === 'vertical' ? ev.clientX : ev.clientY
        onResize((pos - startPos.current) / uiZoom())
        startPos.current = pos
      }
      const onUp = () => {
        target.removeEventListener('pointermove', onMove)
        target.removeEventListener('pointerup', onUp)
      }
      target.addEventListener('pointermove', onMove)
      target.addEventListener('pointerup', onUp)
    },
    [orientation, onResize],
  )

  const onKeyDown = (e: KeyboardEvent<HTMLDivElement>) => {
    if (e.altKey || e.ctrlKey || e.metaKey || e.shiftKey) return
    const [back, forward] = orientation === 'vertical' ? ['ArrowLeft', 'ArrowRight'] : ['ArrowUp', 'ArrowDown']
    if (e.key !== back && e.key !== forward) return
    e.preventDefault()
    onResize(e.key === forward ? KEY_STEP : -KEY_STEP)
  }

  return (
    <div
      className={`resize-handle resize-handle--${orientation}`}
      role="separator"
      aria-label={label}
      aria-orientation={orientation}
      aria-valuenow={Math.round(value)}
      aria-valuemin={min}
      aria-valuemax={max}
      tabIndex={0}
      onPointerDown={onPointerDown}
      onKeyDown={onKeyDown}
    />
  )
}
