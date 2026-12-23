import { act } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { usePluginStatusStore } from '@/core/plugin/pluginStatusStore'
import { createApiProviders } from '@/data/api'
import { mockServerInfo, setMockProbeIncomplete } from '@/data/mock/mockSession'
import { dataMode, dataModeFromInfo, setDataMode } from '@/data/mode'
import type { LiveCapabilities, PluginCatalog, ServerInfo } from '@/data/types'
import { followIncompleteProbe, PLUGIN_DETECT_TTL_MS, RETRY_FIRST_MS, RETRY_MAX_MS } from './capabilityRetry'

const capabilities = (change: Partial<LiveCapabilities>): LiveCapabilities => ({
  crds: false,
  helm: false,
  exec: false,
  optionalResources: [],
  listNamespaces: true,
  namespaces: [],
  defaultNamespace: '',
  execNamespaces: [],
  helmNamespaces: [],
  probeIncomplete: false,
  ...change,
})

const info = (change: Partial<LiveCapabilities>): ServerInfo => ({
  ...mockServerInfo(),
  capabilities: capabilities(change),
})

const UNCHECKED = capabilities({ probeIncomplete: true })
const COMPLETE = capabilities({ crds: true, helm: true, exec: true })

let visibility: DocumentVisibilityState = 'visible'

beforeEach(() => {
  vi.useFakeTimers()
  visibility = 'visible'
  vi.spyOn(document, 'visibilityState', 'get').mockImplementation(() => visibility)
})

afterEach(() => {
  vi.useRealTimers()
  setMockProbeIncomplete(false)
})

function setVisibility(next: DocumentVisibilityState): void {
  visibility = next
  document.dispatchEvent(new Event('visibilitychange'))
}

const catalog: PluginCatalog = { plugins: [], settings: {} }

/** Live providers holding UNCHECKED, with a session whose answers the test queues. */
function liveSession(...answers: ServerInfo[]) {
  const providers = createApiProviders(UNCHECKED)
  setDataMode(dataModeFromInfo('live', info(UNCHECKED)))
  const sessionInfo = vi.fn(async () => answers.shift() ?? info(COMPLETE))
  const listPlugins = vi.fn(async () => catalog)
  return {
    providers: {
      ...providers,
      session: { ...providers.session, info: sessionInfo },
      plugins: { ...providers.plugins, listPlugins },
    },
    sessionInfo,
    listPlugins,
  }
}

it('reports a complete probe in the mock unless a test says otherwise', () => {
  expect(mockServerInfo().capabilities.probeIncomplete).toBe(false)
  setMockProbeIncomplete(true)
  expect(mockServerInfo().capabilities.probeIncomplete).toBe(true)
})

it('applies capabilities that a later probe checked to the providers already held', async () => {
  const { providers, sessionInfo, listPlugins } = liveSession(info(UNCHECKED), info(COMPLETE))
  // What components took from the context before the change.
  const { crd, cluster } = providers
  await expect(crd.listCrds()).rejects.toMatchObject({ code: 'capability_unchecked' })
  const stop = followIncompleteProbe(providers)

  await act(() => vi.advanceTimersByTimeAsync(RETRY_FIRST_MS))
  expect(sessionInfo).toHaveBeenCalledTimes(1)
  expect(dataMode.capabilities?.crds).toBe(false)
  // Backs off: the next poll comes twice as late.
  await act(() => vi.advanceTimersByTimeAsync(RETRY_FIRST_MS))
  expect(sessionInfo).toHaveBeenCalledTimes(1)
  await act(() => vi.advanceTimersByTimeAsync(RETRY_FIRST_MS))
  expect(sessionInfo).toHaveBeenCalledTimes(2)

  expect(dataMode.capabilities).toMatchObject({ crds: true, exec: true, probeIncomplete: false })
  const fetch = vi.spyOn(window, 'fetch').mockImplementation(async () => Response.json([]))
  await expect(crd.listCrds()).resolves.toEqual([])
  await expect(cluster.execCommand('shop', 'web', 'app', 'ls')).resolves.toBeDefined()
  expect(fetch).toHaveBeenCalledTimes(2)
  // Plugin availability (Helm's Detect) is read again now and once its cached result ran out.
  expect(listPlugins).toHaveBeenCalledTimes(1)
  await act(() => vi.advanceTimersByTimeAsync(PLUGIN_DETECT_TTL_MS))
  expect(listPlugins).toHaveBeenCalledTimes(2)
  expect(usePluginStatusStore.getState().loaded).toBe(true)

  // Complete: no more polling.
  await act(() => vi.advanceTimersByTimeAsync(RETRY_MAX_MS * 2))
  expect(sessionInfo).toHaveBeenCalledTimes(2)
  stop()
})

it('caps the back-off and keeps polling through failures', async () => {
  const { providers, sessionInfo } = liveSession()
  sessionInfo.mockRejectedValue(new Error('unreachable'))
  const stop = followIncompleteProbe(providers)
  let elapsed = 0
  for (let wait = RETRY_FIRST_MS; wait < RETRY_MAX_MS; wait *= 2) elapsed += wait
  await act(() => vi.advanceTimersByTimeAsync(elapsed))
  const calls = sessionInfo.mock.calls.length
  await act(() => vi.advanceTimersByTimeAsync(RETRY_MAX_MS))
  expect(sessionInfo).toHaveBeenCalledTimes(calls + 1)
  await act(() => vi.advanceTimersByTimeAsync(RETRY_MAX_MS))
  expect(sessionInfo).toHaveBeenCalledTimes(calls + 2)
  stop()
  await act(() => vi.advanceTimersByTimeAsync(RETRY_MAX_MS * 2))
  expect(sessionInfo).toHaveBeenCalledTimes(calls + 2)
})

it('does not poll while the tab is hidden and catches up when it is shown', async () => {
  const { providers, sessionInfo } = liveSession(info(UNCHECKED))
  const stop = followIncompleteProbe(providers)
  setVisibility('hidden')
  await act(() => vi.advanceTimersByTimeAsync(RETRY_MAX_MS * 4))
  expect(sessionInfo).not.toHaveBeenCalled()
  await act(async () => setVisibility('visible'))
  expect(sessionInfo).toHaveBeenCalledTimes(1)
  stop()
  setVisibility('hidden')
  setVisibility('visible')
  await act(() => vi.advanceTimersByTimeAsync(RETRY_MAX_MS * 4))
  expect(sessionInfo).toHaveBeenCalledTimes(1)
})
