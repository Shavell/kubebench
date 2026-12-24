import { useRef, type FocusEvent } from 'react'

/** No element has the focus: it went to the page body, e.g. because the focused element was removed. */
export function focusLost(): boolean {
  const active = document.activeElement
  return active === null || active === document.body
}

/**
 * Tracks whether the keyboard focus is inside a container (spread the
 * handlers on it). Removing the focused element does not count as leaving,
 * so the container can hand the focus to a replacement (see `focusLost`).
 */
export function useFocusWithin() {
  const inside = useRef(false)
  const onFocus = () => {
    inside.current = true
  }
  const onBlur = (event: FocusEvent<HTMLElement>) => {
    const next = event.relatedTarget
    if (next instanceof Node && event.currentTarget.contains(next)) return
    if (next !== null) {
      inside.current = false
      return
    }
    // The focus went nowhere: a click on the page, or the element's removal.
    const left = event.target
    setTimeout(() => {
      if (left.isConnected && !left.contains(document.activeElement)) inside.current = false
    })
  }
  return { inside, handlers: { onFocus, onBlur } }
}
