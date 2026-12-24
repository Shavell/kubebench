import { screen } from '@testing-library/react'
import { expect, it } from 'vitest'
import { useLayoutStore } from '@/core/store/layoutStore'
import { renderWithApp } from '@/test/render'
import { TabCloseGuard } from './TabCloseGuard'
import { TabStrip } from './TabStrip'

function openTabs(...titles: string[]) {
  for (const title of titles) useLayoutStore.getState().openTab({ id: title, title, kind: 'test' })
  useLayoutStore.getState().setActiveTab(titles[0])
}

const tab = (name: string) => screen.getByRole('tab', { name })
const focused = () => document.activeElement?.getAttribute('aria-label')

it('is a tab list with the active tab as its only tab stop', () => {
  openTabs('pods', 'nodes')
  const { container } = renderWithApp(<TabStrip />)
  expect(screen.getByRole('tablist', { name: 'Editor tabs' })).toBeTruthy()
  expect(tab('pods').getAttribute('aria-selected')).toBe('true')
  expect(tab('nodes').getAttribute('aria-selected')).toBe('false')
  expect(screen.getAllByRole('tab').filter((el) => el.tabIndex === 0)).toEqual([tab('pods')])
  // The close button is not a tab stop of its own.
  const buttons = [...container.querySelectorAll('button')]
  expect(buttons.map((b) => b.tabIndex)).toEqual([-1, -1])
})

it('switches tabs with the arrow keys, Home and End', async () => {
  openTabs('pods', 'nodes', 'events')
  const { user } = renderWithApp(<TabStrip />)
  await user.tab()
  expect(focused()).toBe('pods')
  await user.keyboard('{ArrowRight}')
  expect(focused()).toBe('nodes')
  expect(useLayoutStore.getState().activeTabId).toBe('nodes')
  await user.keyboard('{End}')
  expect(useLayoutStore.getState().activeTabId).toBe('events')
  await user.keyboard('{ArrowRight}')
  expect(focused()).toBe('pods')
  await user.keyboard('{ArrowLeft}')
  expect(focused()).toBe('events')
  await user.keyboard('{Home}')
  expect(focused()).toBe('pods')
  expect(tab('pods').tabIndex).toBe(0)
})

it('closes the focused tab with Delete and keeps the focus in the strip', async () => {
  openTabs('pods', 'nodes')
  const { user } = renderWithApp(<TabStrip />)
  await user.tab()
  await user.keyboard('{Delete}')
  expect(useLayoutStore.getState().tabs.map((t) => t.id)).toEqual(['nodes'])
  expect(focused()).toBe('nodes')
})

it('asks before Delete closes a tab with unsaved changes', async () => {
  openTabs('pods', 'edit')
  useLayoutStore.getState().setTabDirty('edit', true)
  const { user } = renderWithApp(<><TabStrip /><TabCloseGuard /></>)
  await user.tab()
  await user.keyboard('{ArrowRight}{Delete}')
  const dialog = screen.getByRole('alertdialog')
  expect(dialog.textContent).toContain('edit')
  await user.click(screen.getByRole('button', { name: 'Cancel' }))
  expect(useLayoutStore.getState().tabs).toHaveLength(2)
  expect(focused()).toBe('edit')

  await user.keyboard('{Delete}')
  await user.click(screen.getByRole('button', { name: 'Discard and close' }))
  expect(useLayoutStore.getState().tabs.map((t) => t.id)).toEqual(['pods'])
  expect(focused()).toBe('pods')
})
