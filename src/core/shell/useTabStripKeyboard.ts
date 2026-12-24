import { useLayoutEffect, useRef, type KeyboardEvent } from 'react'
import { focusLost, useFocusWithin } from '@/shared/focusWithin'

interface TabStripKeyboard {
  /** Tab ids in display order. */
  ids: string[]
  activeId: string | null
  activate: (id: string) => void
  /** Closes a tab the way its close button does (unsaved changes ask first). */
  close: (id: string) => void
}

/**
 * Keyboard and ARIA for an editor tab strip (WAI-ARIA tabs pattern): the
 * active tab is the one tab stop; Left/Right (wrapping), Home and End
 * switch tabs; Delete closes the focused tab, and the focus then moves to
 * the tab that became active. Keys with modifiers stay with the shortcuts.
 */
export function useTabStripKeyboard({ ids, activeId, activate, close }: TabStripKeyboard) {
  const tabs = useRef(new Map<string, HTMLElement>())
  const focus = useFocusWithin()
  // Delete closed (or asked to close) a tab: its replacement gets the focus.
  const refocus = useRef(false)

  useLayoutEffect(() => {
    if (!(focus.inside.current || refocus.current) || !focusLost()) return
    refocus.current = false
    if (activeId) tabs.current.get(activeId)?.focus()
  })

  const onKeyDown = (event: KeyboardEvent<HTMLElement>, id: string) => {
    if (event.target !== event.currentTarget || event.altKey || event.ctrlKey || event.metaKey || event.shiftKey) return
    const index = ids.indexOf(id)
    let next: string | undefined
    if (event.key === 'ArrowRight') next = ids[(index + 1) % ids.length]
    else if (event.key === 'ArrowLeft') next = ids[(index - 1 + ids.length) % ids.length]
    else if (event.key === 'Home') next = ids[0]
    else if (event.key === 'End') next = ids[ids.length - 1]
    else if (event.key === 'Delete') {
      event.preventDefault()
      refocus.current = true
      close(id)
      return
    }
    if (!next) return
    event.preventDefault()
    activate(next)
    tabs.current.get(next)?.focus()
  }

  return {
    listProps: {
      role: 'tablist',
      onFocus: () => {
        refocus.current = false
        focus.handlers.onFocus()
      },
      onBlur: focus.handlers.onBlur,
    },
    tabProps: (id: string) => ({
      ref: (el: HTMLElement | null) => {
        if (el) tabs.current.set(id, el)
        else tabs.current.delete(id)
      },
      role: 'tab',
      'aria-selected': id === activeId,
      tabIndex: id === activeId ? 0 : -1,
      onKeyDown: (event: KeyboardEvent<HTMLElement>) => onKeyDown(event, id),
    }),
  } as const
}
