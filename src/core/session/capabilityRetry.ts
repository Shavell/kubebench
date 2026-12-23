import { useEffect } from 'react'
import { usePluginStatusStore } from '@/core/plugin/pluginStatusStore'
import { refreshData, useProviders } from '@/data/DataContext'
import { dataMode, useDataMode } from '@/data/mode'
import type { DataProviders } from '@/data/providers'
import { applySession } from './refreshSession'

/** The first wait before /api/info is read again: the age at which the server probes an incomplete result again. */
export const RETRY_FIRST_MS = 15_000
/** The longest wait between two reads, as the server's own retries (design §7.16). */
export const RETRY_MAX_MS = 5 * 60_000
/** How long the server caches a plugin's Detect result (design §4.6). */
export const PLUGIN_DETECT_TTL_MS = 60_000

type RetryProviders = Pick<DataProviders, 'session' | 'updateCapabilities' | 'plugins'>

let pluginReload: ReturnType<typeof setTimeout> | undefined

/**
 * Reads plugin availability again: now, and once more when the Detect
 * results the server cached while the cluster did not answer ran out.
 */
function reloadPlugins(providers: RetryProviders, complete: boolean): void {
  const load = () => void usePluginStatusStore.getState().load(providers.plugins, { assumeAvailable: false })
  load()
  clearTimeout(pluginReload)
  pluginReload = complete ? setTimeout(load, PLUGIN_DETECT_TTL_MS) : undefined
}

const hidden = () => document.visibilityState === 'hidden'

/**
 * Follows a capability probe that could not check everything (design
 * §7.16): reads /api/info again after 15 s, doubling up to 5 min, only
 * while the tab is visible (a read that fell due while it was hidden runs
 * when it is shown again), until the server reports a complete result.
 * Changed capabilities reach the providers already held (applySession),
 * the queries are read again and so is plugin availability. Returns a
 * function that stops it.
 */
export function followIncompleteProbe(providers: RetryProviders): () => void {
  let attempt = 0
  let timer: ReturnType<typeof setTimeout> | undefined
  let due = false
  let stopped = false

  const stop = () => {
    stopped = true
    clearTimeout(timer)
    document.removeEventListener('visibilitychange', onVisibility)
  }
  const schedule = () => {
    const wait = Math.min(RETRY_FIRST_MS * 2 ** attempt, RETRY_MAX_MS)
    attempt++
    timer = setTimeout(() => {
      if (hidden()) due = true
      else void poll()
    }, wait)
  }
  const poll = async () => {
    due = false
    try {
      const info = await providers.session.info()
      if (stopped) return
      const before = JSON.stringify(dataMode.capabilities)
      applySession(info, providers)
      const complete = !info.capabilities.probeIncomplete
      if (JSON.stringify(dataMode.capabilities) !== before) {
        refreshData()
        reloadPlugins(providers, complete)
      }
      if (complete) {
        stop()
        return
      }
    } catch {
      // Unreachable, or another cluster in this browser: try again later.
      // A lost session is handled by SessionGuard.
      if (stopped) return
    }
    schedule()
  }
  function onVisibility() {
    if (due && !hidden()) void poll()
  }

  document.addEventListener('visibilitychange', onVisibility)
  schedule()
  return stop
}

/**
 * While the live session reports an incomplete capability probe, follows
 * it (followIncompleteProbe) so recovered capabilities show without a
 * reload.
 */
export function useCapabilityRetry(): void {
  const providers = useProviders()
  const { mode, capabilities } = useDataMode()
  const incomplete = mode === 'live' && capabilities?.probeIncomplete === true
  useEffect(() => (incomplete ? followIncompleteProbe(providers) : undefined), [incomplete, providers])
}
