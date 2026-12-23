import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import type { ServerPlugin } from '@/data/types'
import { loadExternalPlugin, registerExternalPlugin } from './externalPlugins'
import { usePluginStatusStore } from './pluginStatusStore'
import { registry } from './registry'

let next = 0
let plugin: ServerPlugin

beforeEach(() => {
  vi.useFakeTimers()
  // A fresh id per test: the registry keeps what registered.
  const id = `slow-${next++}`
  plugin = { id, name: 'Slow', external: true, enabled: true, entry: `/plugins/${id}/index.js` } as ServerPlugin
})

afterEach(() => {
  vi.useRealTimers()
  document.head.querySelectorAll('script[data-kubebench-plugin]').forEach((s) => s.remove())
})

/** The <script> the loader added; jsdom does not fetch it, the test plays its events. */
const script = () => document.head.querySelector<HTMLScriptElement>(`script[data-kubebench-plugin="${plugin.id}"]`)
const loadError = () => usePluginStatusStore.getState().externalErrors[plugin.id]

it('a script that registers after the boot stopped waiting is still accepted', async () => {
  const loaded = loadExternalPlugin(plugin)
  await vi.advanceTimersByTimeAsync(5000)
  await loaded
  expect(loadError()).toMatchObject({ reason: 'timeout' })
  expect(script()).not.toBeNull()

  registerExternalPlugin({ id: plugin.id, name: 'Slow' })
  script()!.onload?.(new Event('load'))

  expect(registry.get(plugin.id)).toBeDefined()
  expect(loadError()).toBeUndefined()
})

it('a second load is refused while a late script may still register', async () => {
  void loadExternalPlugin(plugin)
  await vi.advanceTimersByTimeAsync(5000)
  await loadExternalPlugin(plugin)
  expect(document.head.querySelectorAll(`script[data-kubebench-plugin="${plugin.id}"]`)).toHaveLength(1)
})

it('gives up on a script at the hard limit: it may no longer register', async () => {
  void loadExternalPlugin(plugin)
  await vi.advanceTimersByTimeAsync(60_000)
  expect(script()).toBeNull()
  expect(loadError()).toMatchObject({ reason: 'timeout', detail: '60' })
  expect(() => registerExternalPlugin({ id: plugin.id, name: 'Slow' })).toThrow(/not an enabled external plugin/)
})

it('a late script that fails to load reports the failure', async () => {
  void loadExternalPlugin(plugin)
  await vi.advanceTimersByTimeAsync(5000)
  script()!.onerror?.(new Event('error'))
  expect(loadError()).toMatchObject({ reason: 'network' })
  expect(script()).toBeNull()
})
