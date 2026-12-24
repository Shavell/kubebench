import { useLayoutEffect, useRef, useState, type KeyboardEvent, type ReactNode } from 'react'
import clsx from 'clsx'
import { focusLost, useFocusWithin } from './focusWithin'
import { Icon } from './Icon'
import './Tree.css'

export interface TreeNode {
  id: string
  label: string
  /** Muted text after the label, like VSCode's tree item descriptions (e.g. a namespace). */
  description?: string
  icon?: string
  /** Small count bubble on the right, like VSCode badge counts. */
  count?: number
  children?: TreeNode[]
  /** Extra content rendered right-aligned (e.g. a status dot). */
  suffix?: ReactNode
}

interface TreeProps {
  nodes: TreeNode[]
  selectedId?: string | null
  onSelect?: (node: TreeNode) => void
  /** Node ids expanded on first render. */
  defaultExpanded?: string[]
}

interface VisibleNode {
  node: TreeNode
  parentId: string | null
}

/** The nodes shown, in display order, with their parents. */
function visibleNodes(nodes: TreeNode[], expanded: Set<string>, parentId: string | null = null): VisibleNode[] {
  return nodes.flatMap((node) => [
    { node, parentId },
    ...(node.children?.length && expanded.has(node.id) ? visibleNodes(node.children, expanded, node.id) : []),
  ])
}

/** The node nearest to `id` in the previous order that is still shown: before it first (its parent when collapsed), then after it. */
function nearestShown(previous: string[], id: string, shown: Set<string>): string | undefined {
  const index = previous.indexOf(id)
  if (index === -1) return undefined
  for (let i = index - 1; i >= 0; i--) if (shown.has(previous[i])) return previous[i]
  return previous.slice(index + 1).find((x) => shown.has(x))
}

/**
 * Sidebar tree (WAI-ARIA tree pattern): one tab stop; Up/Down, Home/End
 * move; Right opens a node or enters it, Left closes it or goes to the
 * parent; Enter/Space act like a click.
 */
export function Tree({ nodes, selectedId, onSelect, defaultExpanded }: TreeProps) {
  const [expanded, setExpanded] = useState<Set<string>>(
    () => new Set(defaultExpanded ?? nodes.map((n) => n.id)),
  )
  // The node holding the tab stop once the user moved to one.
  const [focusId, setFocusId] = useState<string | null>(null)
  const rows = useRef(new Map<string, HTMLDivElement>())
  const focus = useFocusWithin()

  const visible = visibleNodes(nodes, expanded)
  const order = visible.map((v) => v.node.id)
  const shown = new Set(order)
  const orderKey = JSON.stringify(order)
  const [seen, setSeen] = useState({ key: orderKey, order })
  if (seen.key !== orderKey) {
    // The focused node was collapsed away or removed: its nearest neighbor takes over.
    if (focusId !== null && !shown.has(focusId)) setFocusId(nearestShown(seen.order, focusId, shown) ?? null)
    setSeen({ key: orderKey, order })
  }
  const tabStop =
    focusId !== null && shown.has(focusId) ? focusId : selectedId && shown.has(selectedId) ? selectedId : order[0]

  // The focused row went away with the focus: hand it to the tab stop.
  useLayoutEffect(() => {
    if (tabStop && focus.inside.current && focusLost()) rows.current.get(tabStop)?.focus()
  })

  const setOpen = (id: string, open: boolean) =>
    setExpanded((prev) => {
      const next = new Set(prev)
      if (open) next.add(id)
      else next.delete(id)
      return next
    })

  const activate = (node: TreeNode) => {
    if (node.children?.length) setOpen(node.id, !expanded.has(node.id))
    onSelect?.(node)
  }

  const moveTo = (id: string | null | undefined) => {
    if (id) rows.current.get(id)?.focus()
  }

  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>, { node, parentId }: VisibleNode) => {
    if (event.target !== event.currentTarget || event.altKey || event.ctrlKey || event.metaKey || event.shiftKey) return
    const index = order.indexOf(node.id)
    const open = expanded.has(node.id)
    const hasChildren = !!node.children?.length
    switch (event.key) {
      case 'ArrowDown':
        moveTo(order[index + 1])
        break
      case 'ArrowUp':
        moveTo(order[index - 1])
        break
      case 'Home':
        moveTo(order[0])
        break
      case 'End':
        moveTo(order[order.length - 1])
        break
      case 'ArrowRight':
        if (hasChildren && !open) setOpen(node.id, true)
        else if (hasChildren) moveTo(node.children![0].id)
        break
      case 'ArrowLeft':
        if (hasChildren && open) setOpen(node.id, false)
        else moveTo(parentId)
        break
      case 'Enter':
      case ' ':
        activate(node)
        break
      default:
        return
    }
    event.preventDefault()
  }

  const renderNodes = (list: TreeNode[], depth: number, parentId: string | null): ReactNode =>
    list.map((node, index) => {
      const hasChildren = !!node.children?.length
      const isExpanded = expanded.has(node.id)
      return (
        <div key={node.id} role="none">
          <div
            ref={(el) => {
              if (el) rows.current.set(node.id, el)
              else rows.current.delete(node.id)
            }}
            role="treeitem"
            aria-level={depth + 1}
            aria-setsize={list.length}
            aria-posinset={index + 1}
            aria-expanded={hasChildren ? isExpanded : undefined}
            aria-selected={selectedId === node.id}
            tabIndex={node.id === tabStop ? 0 : -1}
            className={clsx('kb-tree__row', selectedId === node.id && 'kb-tree__row--selected')}
            style={{ paddingLeft: 8 + depth * 14 }}
            onFocus={(event) => {
              if (event.target === event.currentTarget) setFocusId(node.id)
            }}
            onClick={() => activate(node)}
            onKeyDown={(event) => onKeyDown(event, { node, parentId })}
          >
            <span className="kb-tree__twistie">
              {hasChildren && <Icon name={isExpanded ? 'chevron-down' : 'chevron-right'} size={14} />}
            </span>
            {node.icon && <Icon name={node.icon} size={14} className="kb-tree__icon" />}
            <span className="kb-tree__label">
              {node.label}
              {node.description && <span className="kb-tree__description">{node.description}</span>}
            </span>
            {node.suffix}
            {node.count !== undefined && <span className="kb-tree__count">{node.count}</span>}
          </div>
          {hasChildren && isExpanded && (
            <div role="group">{renderNodes(node.children!, depth + 1, node.id)}</div>
          )}
        </div>
      )
    })

  return (
    <div className="kb-tree" role="tree" {...focus.handlers}>
      {renderNodes(nodes, 0, null)}
    </div>
  )
}
