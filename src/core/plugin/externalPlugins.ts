import type { ServerPlugin } from '@/data/types'
import { PLUGIN_ID_PATTERN } from '@/data/rules'
import { usePluginStatusStore, type PluginLoadError } from './pluginStatusStore'
import { registry } from './registry'
import type { PluginManifest as SdkPluginManifest } from './sdk/kubebench'

/**
 * Runtime-loaded UI plugins (design §6.8). Each enabled external plugin in
 * the /api/plugins catalog gets a <script> for its entry; the script calls
 * `window.KubeBench.registerPlugin(manifest)` while it runs. Failures are
 * recorded in the plugin status store, where the Extensions view shows them.
 */

/** How long boot waits for a script; after it the plugin shows a timeout but may still register. */
const LOAD_TIMEOUT_MS = 5000
/** After this a script that is still loading is given up: it may no longer register. */
const LATE_LIMIT_MS = 60_000

/**
 * A plugin between its turn in the queue and the end of its script.
 * `waiting`: queued behind the plugin that loads; `loading`: its script
 * loads and nothing else does; `late`: boot stopped waiting for it
 * (LOAD_TIMEOUT_MS) and the next plugin loads, but it may still register.
 */
type Slot = {
  id: string
  state: 'waiting' | 'loading' | 'late'
  registered: boolean
  script: HTMLScriptElement | null
  start: () => void
}

/** Every slot by plugin id: only these plugins may register, each once. */
const slots = new Map<string, Slot>()
/** Plugins waiting for their turn, in order. */
const queue: Slot[] = []
/** The plugin whose script loads now: one at a time. */
let loadingNow: Slot | null = null

/** Starts the next waiting plugin unless one is loading. */
function startNext(): void {
  while (!loadingNow && queue.length > 0) queue.shift()!.start()
}

/** Ends slot's turn: the next plugin may load. */
function endTurn(slot: Slot): void {
  if (loadingNow !== slot) return
  loadingNow = null
  startNext()
}

/**
 * The plugin a registerPlugin call comes from. While a plugin's script
 * runs, the call is that plugin's (document.currentScript); otherwise it
 * is the plugin that loads now. Only when none loads may a plugin that
 * boot stopped waiting for register under its own id.
 */
function callerSlot(id: string): Slot | null {
  const running = document.currentScript
  if (running) {
    for (const slot of slots.values()) if (slot.script === running) return slot
  }
  if (loadingNow) return loadingNow
  const late = slots.get(id)
  return late?.state === 'late' ? late : null
}

const isObject = (value: unknown): value is Record<string, unknown> =>
  typeof value === 'object' && value !== null

/**
 * `window.KubeBench.registerPlugin`. Throws (inside the plugin's script,
 * where the loader reports it) for a malformed manifest or an id that is
 * not the external plugin the call comes from, so a plugin can neither
 * register under another plugin's id nor declare itself core.
 */
export function registerExternalPlugin(manifest: SdkPluginManifest): void {
  if (!isObject(manifest) || typeof manifest.id !== 'string' || typeof manifest.name !== 'string') {
    throw new Error('KubeBench.registerPlugin: the manifest needs a string id and name')
  }
  const slot = callerSlot(manifest.id)
  if (!slot || slot.id !== manifest.id) {
    throw new Error(`KubeBench.registerPlugin: "${manifest.id}" is not an enabled external plugin that is loading`)
  }
  if (slot.registered) throw new Error(`KubeBench.registerPlugin: "${manifest.id}" is already registered`)
  const server = usePluginStatusStore.getState().serverPlugins[manifest.id]
  registry.register({ ...manifest, version: manifest.version ?? server?.version, core: false }, 'external')
  slot.registered = true
  // A slow script that boot stopped waiting for: it is not broken after all.
  if (slot.state === 'late') usePluginStatusStore.getState().setExternalError(manifest.id, null)
}

/** The plugin's script URL, if the catalog entry points into its own /plugins/<id>/ directory. */
function entryUrl(plugin: ServerPlugin): URL | null {
  if (!PLUGIN_ID_PATTERN.test(plugin.id)) return null
  try {
    const url = new URL(plugin.entry, window.location.origin)
    const inPluginDir = url.pathname.startsWith(`/plugins/${plugin.id}/`)
    return url.origin === window.location.origin && inPluginDir ? url : null
  } catch {
    return null
  }
}

/**
 * Loads one external plugin's script, after the plugins queued before it:
 * one script loads at a time, so that a registration belongs to it.
 * Resolves when it registered or failed, or LOAD_TIMEOUT_MS after its
 * script was added with a timeout error (never rejects); then the next
 * plugin loads. A script that is still loading may register until
 * LATE_LIMIT_MS, which clears the error; meanwhile the plugin is not
 * loaded again.
 */
export function loadExternalPlugin(plugin: ServerPlugin): Promise<void> {
  const store = usePluginStatusStore.getState()
  if (registry.get(plugin.id) || slots.has(plugin.id)) return Promise.resolve()
  store.setExternalError(plugin.id, null)
  const url = entryUrl(plugin)
  if (!url) {
    store.setExternalError(plugin.id, { reason: 'invalidEntry', detail: plugin.entry })
    return Promise.resolve()
  }
  const { href, pathname } = url

  return new Promise((resolve) => {
    const slot: Slot = { id: plugin.id, state: 'waiting', registered: false, script: null, start }
    slots.set(plugin.id, slot)
    queue.push(slot)
    startNext()

    function start() {
      slot.state = 'loading'
      loadingNow = slot
      const script = document.createElement('script')
      slot.script = script
      let thrown: string | null = null

      // An exception while the script runs (including one from registerPlugin)
      // reaches window.onerror, not the script's error event.
      const onWindowError = (event: ErrorEvent) => {
        if (event.filename === href) thrown ??= event.message
      }
      const finish = (error: PluginLoadError | null) => {
        clearTimeout(timer)
        clearTimeout(limit)
        window.removeEventListener('error', onWindowError)
        script.onload = script.onerror = null
        slots.delete(plugin.id)
        if (error) {
          script.remove()
          usePluginStatusStore.getState().setExternalError(plugin.id, error)
        }
        resolve()
        endTurn(slot)
      }
      const seconds = (ms: number) => String(ms / 1000)
      // Boot goes on without the plugin and the next one loads; the script
      // keeps its chance to register.
      const timer = setTimeout(() => {
        slot.state = 'late'
        usePluginStatusStore.getState().setExternalError(plugin.id, { reason: 'timeout', detail: seconds(LOAD_TIMEOUT_MS) })
        resolve()
        endTurn(slot)
      }, LOAD_TIMEOUT_MS)
      const limit = setTimeout(
        () => finish(slot.registered ? null : { reason: 'timeout', detail: seconds(LATE_LIMIT_MS) }),
        LATE_LIMIT_MS,
      )

      window.addEventListener('error', onWindowError)
      script.onload = () => {
        if (slot.registered) finish(null)
        else if (thrown) finish({ reason: 'threw', detail: thrown })
        else finish({ reason: 'notRegistered' })
      }
      script.onerror = () => finish({ reason: 'network', detail: pathname })
      script.src = href
      script.async = true
      script.dataset.kubebenchPlugin = plugin.id
      document.head.append(script)
    }
  })
}

/**
 * Loads every enabled external plugin of the catalog, one after another
 * in catalog order. Resolves when each registered, failed or timed out.
 */
export async function loadExternalPlugins(plugins: ServerPlugin[]): Promise<void> {
  const enabled = plugins.filter((p) => p.external && p.enabled && p.entry)
  await Promise.all(enabled.map(loadExternalPlugin))
}
