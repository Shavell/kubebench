import { act, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { TabCloseGuard } from '@/core/shell/TabCloseGuard'
import { useLayoutStore } from '@/core/store/layoutStore'
import { useToastStore } from '@/shared/notify'
import { switchCluster, unloadAllowed } from './switchCluster'

const reload = vi.fn()
const realLocation = window.location

beforeEach(() => {
  reload.mockReset()
  Object.defineProperty(window, 'location', { configurable: true, value: { ...realLocation, reload } })
})

afterEach(() => {
  Object.defineProperty(window, 'location', { configurable: true, value: realLocation })
})

function dirtyTab() {
  useLayoutStore.getState().openTab({ id: 'yaml:web', title: 'web', kind: 'yaml', props: {} })
  useLayoutStore.getState().setTabDirty('yaml:web', true)
}

const dirty = () => useLayoutStore.getState().tabs.find((t) => t.id === 'yaml:web')?.dirty

it('switches and reloads at once without unsaved changes', async () => {
  const activateCluster = vi.fn().mockResolvedValue(undefined)
  expect(await switchCluster({ activateCluster }, 2)).toBe(true)
  expect(activateCluster).toHaveBeenCalledWith(2)
  expect(reload).toHaveBeenCalled()
  expect(unloadAllowed()).toBe(true)
})

it('asks first with unsaved changes; cancelling leaves the server alone', async () => {
  render(<TabCloseGuard />)
  dirtyTab()
  const activateCluster = vi.fn().mockResolvedValue(undefined)
  let switched: Promise<boolean> = Promise.resolve(false)
  act(() => { switched = switchCluster({ activateCluster }, 2) })
  const dialog = await screen.findByRole('alertdialog')
  expect(dialog.textContent).toContain('Switching the cluster discards')
  await act(async () => { fireEvent.click(screen.getByRole('button', { name: 'Cancel' })) })
  expect(await switched).toBe(false)
  expect(activateCluster).not.toHaveBeenCalled()
  expect(reload).not.toHaveBeenCalled()
  expect(dirty()).toBe(true)
})

it('a failed switch after discarding keeps the unsaved changes and the page', async () => {
  render(<TabCloseGuard />)
  dirtyTab()
  const onActivating = vi.fn()
  const activateCluster = vi.fn().mockRejectedValue(new Error('cluster unreachable'))
  let switched: Promise<boolean> = Promise.resolve(true)
  act(() => { switched = switchCluster({ activateCluster }, 2, onActivating) })
  await act(async () => { fireEvent.click(await screen.findByRole('button', { name: 'Discard and switch' })) })
  expect(await switched).toBe(false)
  expect(onActivating).toHaveBeenCalled()
  expect(activateCluster).toHaveBeenCalledWith(2)
  expect(reload).not.toHaveBeenCalled()
  expect(dirty()).toBe(true)
  expect(useToastStore.getState().toasts.at(-1)).toMatchObject({ kind: 'error' })
})

it('after discarding, the switch reloads without the browser asking again', async () => {
  render(<TabCloseGuard />)
  dirtyTab()
  const activateCluster = vi.fn().mockResolvedValue(undefined)
  let switched: Promise<boolean> = Promise.resolve(false)
  act(() => { switched = switchCluster({ activateCluster }, 2) })
  const before = new Event('beforeunload', { cancelable: true })
  window.dispatchEvent(before)
  expect(before.defaultPrevented).toBe(true)
  await act(async () => { fireEvent.click(await screen.findByRole('button', { name: 'Discard and switch' })) })
  expect(await switched).toBe(true)
  expect(reload).toHaveBeenCalled()
  const leave = new Event('beforeunload', { cancelable: true })
  window.dispatchEvent(leave)
  expect(leave.defaultPrevented).toBe(false)
})
