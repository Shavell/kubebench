import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { expect, it, vi } from 'vitest'
import { Tree, type TreeNode } from './Tree'

const nodes: TreeNode[] = [
  { id: 'releases', label: 'Releases', children: [{ id: 'web', label: 'web' }, { id: 'db', label: 'db' }] },
  { id: 'repos', label: 'Repositories', children: [{ id: 'bitnami', label: 'bitnami' }] },
  { id: 'install', label: 'Install' },
]

const item = (name: string) => screen.getByRole('treeitem', { name })
const focused = () => document.activeElement?.textContent

it('exposes the tree, its levels, expansion and selection', () => {
  render(<Tree nodes={nodes} selectedId="db" defaultExpanded={['releases']} />)
  expect(screen.getByRole('tree')).toBeTruthy()
  expect(item('Releases').getAttribute('aria-expanded')).toBe('true')
  expect(item('Releases').getAttribute('aria-level')).toBe('1')
  expect(item('Repositories').getAttribute('aria-expanded')).toBe('false')
  expect(item('Install').hasAttribute('aria-expanded')).toBe(false)
  expect(item('db').getAttribute('aria-level')).toBe('2')
  expect(item('db').getAttribute('aria-selected')).toBe('true')
  expect(item('web').getAttribute('aria-selected')).toBe('false')
  expect(screen.getAllByRole('group')).toHaveLength(1)
  // One tab stop: the selected node.
  expect(screen.getAllByRole('treeitem').filter((el) => el.tabIndex === 0)).toEqual([item('db')])
})

it('moves, expands, collapses and activates with the keyboard', async () => {
  const user = userEvent.setup()
  const onSelect = vi.fn()
  render(<Tree nodes={nodes} onSelect={onSelect} defaultExpanded={['releases']} />)

  await user.tab()
  expect(focused()).toBe('Releases')
  await user.keyboard('{ArrowDown}{ArrowDown}')
  expect(focused()).toBe('db')
  await user.keyboard('{ArrowDown}')
  expect(focused()).toBe('Repositories')
  // Right opens a closed node, then enters it.
  await user.keyboard('{ArrowRight}')
  expect(item('Repositories').getAttribute('aria-expanded')).toBe('true')
  await user.keyboard('{ArrowRight}')
  expect(focused()).toBe('bitnami')
  // Left goes to the parent, then closes it.
  await user.keyboard('{ArrowLeft}')
  expect(focused()).toBe('Repositories')
  await user.keyboard('{ArrowLeft}')
  expect(item('Repositories').getAttribute('aria-expanded')).toBe('false')
  expect(screen.queryByRole('treeitem', { name: 'bitnami' })).toBeNull()
  await user.keyboard('{End}')
  expect(focused()).toBe('Install')
  await user.keyboard('{Home}')
  expect(focused()).toBe('Releases')
  await user.keyboard('{ArrowUp}')
  expect(focused()).toBe('Releases')

  await user.keyboard('{End}{Enter}')
  expect(onSelect).toHaveBeenLastCalledWith(nodes[2])
  await user.keyboard('{ArrowUp} ')
  expect(onSelect).toHaveBeenLastCalledWith(nodes[1])
  // Activating a parent toggles it, like a click.
  expect(item('Repositories').getAttribute('aria-expanded')).toBe('true')
  // The roving tab stop follows the focus.
  expect(screen.getAllByRole('treeitem').filter((el) => el.tabIndex === 0)).toEqual([item('Repositories')])
})

it('leaves keys with modifiers to the shortcuts', async () => {
  const user = userEvent.setup()
  render(<Tree nodes={nodes} defaultExpanded={[]} />)
  await user.tab()
  await user.keyboard('{Control>}{ArrowDown}{/Control}')
  expect(focused()).toBe('Releases')
})

it('moves the focus to the nearest visible node when the focused one goes away', async () => {
  const user = userEvent.setup()
  const { rerender } = render(<Tree nodes={nodes} defaultExpanded={['releases']} />)
  await user.tab()
  await user.keyboard('{ArrowDown}{ArrowDown}')
  expect(focused()).toBe('db')

  // Deleted: the node before it.
  rerender(<Tree nodes={[{ ...nodes[0], children: [{ id: 'web', label: 'web' }] }, ...nodes.slice(1)]} defaultExpanded={['releases']} />)
  expect(focused()).toBe('web')
  expect(item('web').tabIndex).toBe(0)

  // Collapsed away (a click on the parent): the parent.
  await user.click(screen.getByText('Releases'))
  expect(focused()).toBe('Releases')

  // The first node deleted: the next one.
  rerender(<Tree nodes={nodes.slice(1)} defaultExpanded={['releases']} />)
  expect(focused()).toBe('Repositories')
})

it('does not take the focus back after it left the tree', async () => {
  const user = userEvent.setup()
  const { rerender } = render(
    <>
      <Tree nodes={nodes} defaultExpanded={[]} />
      <input aria-label="elsewhere" />
    </>,
  )
  await user.tab()
  expect(focused()).toBe('Releases')
  await user.click(screen.getByRole('textbox'))
  rerender(
    <>
      <Tree nodes={nodes.slice(1)} defaultExpanded={[]} />
      <input aria-label="elsewhere" />
    </>,
  )
  expect(document.activeElement).toBe(screen.getByRole('textbox'))
  expect(item('Repositories').tabIndex).toBe(0)
})
