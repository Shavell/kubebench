import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { ServerPlugin } from '@/data/types'
import { loadExternalPlugin, loadExternalPlugins, registerExternalPlugin } from './externalPlugins'
import { usePluginStatusStore } from './pluginStatusStore'
import { registry } from './registry'
import type { PluginManifest } from './sdk/kubebench'

// The loader's isolation checks (design §6.8): a catalog entry only loads a
// script from the plugin's own /plugins/<id>/ directory on KubeBench's
// origin, and only a plugin whose script is loading may register, once,
// under its own id and never as core. jsdom does not run the scripts: the
// tests fire their load, error and window error events themselves.

// The registry is a module singleton: every test uses ids of its own.
let serial = 0
const uniqueId = (name = 'ext') => `${name}-${++serial}`

function catalogEntry(id: string, entry = `/plugins/${id}/index.js`): ServerPlugin {
  return {
    id, name: id, version: '1.2.3', description: '', category: 'tools',
    builtin: false, external: true, enabled: true, entry, status: { available: true },
  }
}

const scriptOf = (id: string) => document.head.querySelector<HTMLScriptElement>(`script[data-kubebench-plugin="${id}"]`)
const errorOf = (id: string) => usePluginStatusStore.getState().externalErrors[id]

/** Starts loading a plugin and returns its pending load and script element. */
function startLoad(id: string): { done: Promise<void>; script: HTMLScriptElement } {
  const done = loadExternalPlugin(catalogEntry(id))
  const script = scriptOf(id)
  if (!script) throw new Error(`no script element for ${id}`)
  return { done, script }
}

const manifest = (id: string, extra: Partial<PluginManifest> = {}): PluginManifest => ({ id, name: 'Plugin ' + id, ...extra })

beforeEach(() => {
  vi.useFakeTimers()
})

afterEach(() => {
  vi.useRealTimers()
  for (const script of document.head.querySelectorAll('script[data-kubebench-plugin]')) script.remove()
})

describe('loadExternalPlugin: the entry must lie in the plugin’s own directory', () => {
  const origin = () => window.location.origin
  const refused: [string, (id: string) => string][] = [
    ['another origin', (id) => `https://plugins.example/plugins/${id}/index.js`],
    ['a protocol-relative URL', (id) => `//plugins.example/plugins/${id}/index.js`],
    ['another plugin’s directory', () => '/plugins/other/index.js'],
    ['a directory that only starts with the id', (id) => `/plugins/${id}x/index.js`],
    ['the plugins root', () => '/plugins/index.js'],
    ['a dot-dot segment', (id) => `/plugins/${id}/../other/index.js`],
    ['an encoded dot-dot segment', (id) => `/plugins/${id}/%2e%2e/other/index.js`],
    ['an upper-case encoded dot-dot segment', (id) => `/plugins/${id}/%2E%2E/other/index.js`],
    ['a half-encoded dot-dot segment', (id) => `/plugins/${id}/.%2e/other/index.js`],
    ['a relative path that leaves the directory', (id) => `../../plugins/${id}/../other/index.js`],
    ['another scheme', (id) => `javascript:void '/plugins/${id}/'`],
    ['an absolute URL on the same host but another port', (id) => `${origin().replace(/:\d+$/, '')}:1/plugins/${id}/index.js`],
  ]
  it.each(refused)('refuses %s', async (_case, entryFor) => {
    const id = uniqueId()
    const entry = entryFor(id)
    await loadExternalPlugin(catalogEntry(id, entry))
    expect(errorOf(id)).toEqual({ reason: 'invalidEntry', detail: entry })
    expect(scriptOf(id)).toBeNull()
    expect(() => registerExternalPlugin(manifest(id))).toThrow(/not an enabled external plugin that is loading/)
  })

  it.each(['Upper', '-leading', 'with_underscore', 'a'.repeat(41), '../x'])('refuses the id %j', async (id) => {
    await loadExternalPlugin(catalogEntry(id, `/plugins/${id}/index.js`))
    expect(errorOf(id)).toMatchObject({ reason: 'invalidEntry' })
    expect(scriptOf(id)).toBeNull()
  })

  it.each([
    ['a path in the directory', (id: string) => `/plugins/${id}/dist/index.js`],
    ['an absolute URL on KubeBench’s origin', (id: string) => `${origin()}/plugins/${id}/index.js`],
    ['a dot-dot segment that stays inside', (id: string) => `/plugins/${id}/dist/../index.js`],
  ])('loads %s', async (_case, entryFor) => {
    const id = uniqueId()
    const done = loadExternalPlugin(catalogEntry(id, entryFor(id)))
    const script = scriptOf(id)
    expect(script).not.toBeNull()
    expect(new URL(script!.src).pathname.startsWith(`/plugins/${id}/`)).toBe(true)
    registerExternalPlugin(manifest(id))
    script!.dispatchEvent(new Event('load'))
    await done
    expect(errorOf(id)).toBeUndefined()
  })
})

describe('registerExternalPlugin', () => {
  it('registers the loading plugin once, as an external plugin that is never core', async () => {
    const id = uniqueId()
    usePluginStatusStore.setState((s) => ({ serverPlugins: { ...s.serverPlugins, [id]: catalogEntry(id) } }))
    const { done, script } = startLoad(id)
    registerExternalPlugin(manifest(id, { core: true } as Partial<PluginManifest>))
    expect(registry.get(id)).toMatchObject({ id, core: false, version: '1.2.3' })
    expect(registry.sourceOf(id)).toBe('external')
    expect(() => registerExternalPlugin(manifest(id))).toThrow(/already registered/)
    script.dispatchEvent(new Event('load'))
    await done
    expect(errorOf(id)).toBeUndefined()
    expect(script.isConnected).toBe(true)
    expect(vi.getTimerCount()).toBe(0)
    // The slot is gone once the script ran.
    expect(() => registerExternalPlugin(manifest(id))).toThrow(/not an enabled external plugin that is loading/)
  })

  it('refuses an id that is not loading, also while another plugin loads', async () => {
    const id = uniqueId()
    const { done, script } = startLoad(id)
    expect(() => registerExternalPlugin(manifest(uniqueId('other')))).toThrow(/not an enabled external plugin that is loading/)
    expect(() => registerExternalPlugin(manifest('workbench'))).toThrow(/not an enabled external plugin that is loading/)
    script.dispatchEvent(new Event('load'))
    await done
    expect(errorOf(id)).toEqual({ reason: 'notRegistered' })
  })

  it.each([
    ['no manifest', undefined],
    ['no id', { name: 'Nameless' }],
    ['a numeric id', { id: 7, name: 'Seven' }],
    ['no name', { id: 'PLACEHOLDER' }],
  ])('refuses a manifest with %s', async (_case, value) => {
    const id = uniqueId()
    const { done, script } = startLoad(id)
    const bad = value && 'id' in value && value.id === 'PLACEHOLDER' ? { ...value, id } : value
    expect(() => registerExternalPlugin(bad as unknown as PluginManifest)).toThrow(/needs a string id and name/)
    expect(registry.get(id)).toBeUndefined()
    script.dispatchEvent(new Event('load'))
    await done
    expect(errorOf(id)).toEqual({ reason: 'notRegistered' })
  })
})

describe('loadExternalPlugin: failures are recorded and cleaned up', () => {
  function watchListeners() {
    const added = vi.spyOn(window, 'addEventListener')
    const removed = vi.spyOn(window, 'removeEventListener')
    return () => {
      const handlers = added.mock.calls.filter(([type]) => type === 'error').map(([, handler]) => handler)
      expect(handlers).toHaveLength(1)
      expect(removed.mock.calls.filter(([type]) => type === 'error').map(([, handler]) => handler)).toEqual(handlers)
    }
  }

  function expectCleanedUp(id: string, script: HTMLScriptElement) {
    expect(script.isConnected).toBe(false)
    expect(script.onload).toBeNull()
    expect(script.onerror).toBeNull()
    expect(vi.getTimerCount()).toBe(0)
    expect(registry.get(id)).toBeUndefined()
    expect(() => registerExternalPlugin(manifest(id))).toThrow(/not an enabled external plugin that is loading/)
  }

  it('records a script that failed to load as a network error', async () => {
    const id = uniqueId()
    const listeners = watchListeners()
    const { done, script } = startLoad(id)
    script.dispatchEvent(new Event('error'))
    await done
    expect(errorOf(id)).toEqual({ reason: 'network', detail: `/plugins/${id}/index.js` })
    expectCleanedUp(id, script)
    listeners()
  })

  it('records the exception the plugin’s own script threw', async () => {
    const id = uniqueId()
    const listeners = watchListeners()
    const { done, script } = startLoad(id)
    // An error of another script is not this plugin's.
    window.dispatchEvent(new ErrorEvent('error', { message: 'unrelated', filename: `${window.location.origin}/plugins/other/index.js` }))
    window.dispatchEvent(new ErrorEvent('error', { message: 'boom', filename: script.src }))
    window.dispatchEvent(new ErrorEvent('error', { message: 'later', filename: script.src }))
    script.dispatchEvent(new Event('load'))
    await done
    expect(errorOf(id)).toEqual({ reason: 'threw', detail: 'boom' })
    expectCleanedUp(id, script)
    listeners()
  })

  it('records a script that ran without registering', async () => {
    const id = uniqueId()
    const listeners = watchListeners()
    const { done, script } = startLoad(id)
    window.dispatchEvent(new ErrorEvent('error', { message: 'unrelated', filename: `${window.location.origin}/plugins/other/index.js` }))
    script.dispatchEvent(new Event('load'))
    await done
    expect(errorOf(id)).toEqual({ reason: 'notRegistered' })
    expectCleanedUp(id, script)
    listeners()
  })

  it('clears an earlier error when the plugin loads again', async () => {
    const id = uniqueId()
    const first = startLoad(id)
    first.script.dispatchEvent(new Event('error'))
    await first.done
    expect(errorOf(id)).toMatchObject({ reason: 'network' })
    const second = startLoad(id)
    expect(errorOf(id)).toBeUndefined()
    registerExternalPlugin(manifest(id))
    second.script.dispatchEvent(new Event('load'))
    await second.done
    expect(errorOf(id)).toBeUndefined()
  })

  it('does not load a plugin twice at once or after it registered', async () => {
    const id = uniqueId()
    const { done, script } = startLoad(id)
    await loadExternalPlugin(catalogEntry(id))
    expect(document.head.querySelectorAll(`script[data-kubebench-plugin="${id}"]`)).toHaveLength(1)
    registerExternalPlugin(manifest(id))
    script.dispatchEvent(new Event('load'))
    await done
    await loadExternalPlugin(catalogEntry(id))
    expect(document.head.querySelectorAll(`script[data-kubebench-plugin="${id}"]`)).toHaveLength(1)
  })
})

describe('external plugins load one after another', () => {
  /** Runs fn while document.currentScript is script, as while that script's code runs. */
  function whileRunning(script: HTMLScriptElement, fn: () => void) {
    Object.defineProperty(document, 'currentScript', { configurable: true, get: () => script })
    try {
      fn()
    } finally {
      delete (document as { currentScript?: unknown }).currentScript
    }
  }

  it('injects the next script only when the one before has finished', async () => {
    const [a, b] = [uniqueId(), uniqueId()]
    const first = loadExternalPlugin(catalogEntry(a))
    const second = loadExternalPlugin(catalogEntry(b))
    expect(scriptOf(a)).not.toBeNull()
    expect(scriptOf(b)).toBeNull()
    // b waits for its turn: it cannot register yet, not even under its own id.
    expect(() => registerExternalPlugin(manifest(b))).toThrow(/not an enabled external plugin that is loading/)
    registerExternalPlugin(manifest(a))
    scriptOf(a)!.dispatchEvent(new Event('load'))
    await first
    expect(scriptOf(b)).not.toBeNull()
    registerExternalPlugin(manifest(b))
    scriptOf(b)!.dispatchEvent(new Event('load'))
    await second
    expect(registry.get(a)).toBeDefined()
    expect(registry.get(b)).toBeDefined()
  })

  it('binds a registration to the plugin that is loading: another id is refused', async () => {
    const [a, b] = [uniqueId(), uniqueId()]
    const first = loadExternalPlugin(catalogEntry(a))
    const second = loadExternalPlugin(catalogEntry(b))
    // Whatever registers now registers for a, so b's id is refused.
    expect(() => registerExternalPlugin(manifest(b))).toThrow(/not an enabled external plugin that is loading/)
    expect(registry.get(b)).toBeUndefined()
    scriptOf(a)!.dispatchEvent(new Event('load'))
    await first
    expect(errorOf(a)).toEqual({ reason: 'notRegistered' })
    // a's slot is closed: its id is refused while b loads.
    expect(() => registerExternalPlugin(manifest(a))).toThrow(/not an enabled external plugin that is loading/)
    registerExternalPlugin(manifest(b))
    scriptOf(b)!.dispatchEvent(new Event('load'))
    await second
    expect(errorOf(b)).toBeUndefined()
  })

  it('starts the next plugin when boot stops waiting for a slow one, which may still register itself', async () => {
    const [slow, next] = [uniqueId(), uniqueId()]
    const first = loadExternalPlugin(catalogEntry(slow))
    const second = loadExternalPlugin(catalogEntry(next))
    await vi.advanceTimersByTimeAsync(5000)
    await first
    expect(errorOf(slow)).toMatchObject({ reason: 'timeout' })
    const slowScript = scriptOf(slow)!
    const nextScript = scriptOf(next)!
    expect(nextScript).not.toBeNull()
    // While next loads, a call from outside both scripts is next's, and so
    // is a call from next's own code: neither may take the slow plugin's id.
    expect(() => registerExternalPlugin(manifest(slow))).toThrow(/not an enabled external plugin that is loading/)
    whileRunning(nextScript, () => {
      expect(() => registerExternalPlugin(manifest(slow))).toThrow(/not an enabled external plugin that is loading/)
    })
    // The slow plugin's own script, running at last, registers itself.
    whileRunning(slowScript, () => {
      expect(() => registerExternalPlugin(manifest(next))).toThrow(/not an enabled external plugin that is loading/)
      registerExternalPlugin(manifest(slow))
    })
    slowScript.dispatchEvent(new Event('load'))
    expect(registry.get(slow)).toBeDefined()
    expect(errorOf(slow)).toBeUndefined()
    registerExternalPlugin(manifest(next))
    nextScript.dispatchEvent(new Event('load'))
    await second
    expect(errorOf(next)).toBeUndefined()
  })

  it('boot waits for each plugin in turn, at most its load timeout', async () => {
    const [slow, next] = [uniqueId(), uniqueId()]
    let booted = false
    const boot = loadExternalPlugins([catalogEntry(slow), catalogEntry(next)]).then(() => (booted = true))
    await vi.advanceTimersByTimeAsync(4999)
    expect(scriptOf(next)).toBeNull()
    await vi.advanceTimersByTimeAsync(1)
    expect(scriptOf(next)).not.toBeNull()
    expect(booted).toBe(false)
    registerExternalPlugin(manifest(next))
    scriptOf(next)!.dispatchEvent(new Event('load'))
    await boot
    expect(errorOf(slow)).toMatchObject({ reason: 'timeout' })
    expect(errorOf(next)).toBeUndefined()
    scriptOf(slow)!.dispatchEvent(new Event('load'))
    expect(errorOf(slow)).toEqual({ reason: 'notRegistered' })
  })
})
