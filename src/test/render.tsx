import { act, render, type RenderResult } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ReactElement, ReactNode } from 'react'
import { vi } from 'vitest'
import type { StoreApi } from 'zustand'
import '@/core/locales' // registers the platform strings
import { useDisplayStore } from '@/core/store/displayStore'
import { useLayoutStore } from '@/core/store/layoutStore'
import { useSettingsStore } from '@/core/store/settingsStore'
import { DataContext } from '@/data/DataContext'
import { setDataMode } from '@/data/mode'
import type { DataProviders } from '@/data/providers'
import type { ClusterRole, SessionImpersonation, SessionPermissions } from '@/data/types'
import { i18n, registerTranslations } from '@/i18n'

/**
 * Component-test helper (`npm run test:components`).
 *
 *   const answer = deferred<Pod[]>()
 *   renderWithApp(<Page />, { providers: { cluster: { listPods: () => answer.promise } } })
 *   answer.resolve([])
 *
 * - Providers: only what a test names exists; any other call is rejected.
 * - Session: `role` and `impersonation` set what usePermission/Can see.
 * - Language: English, with every plugin's English bundle registered.
 * - Isolation: stores, localStorage and mocks are reset before each test.
 */

/** A promise the test settles itself, to hold an answer back until the UI moved on. */
export interface Deferred<T> {
  promise: Promise<T>
  resolve: (value: T) => void
  reject: (reason: unknown) => void
}

export function deferred<T>(): Deferred<T> {
  let resolve!: (value: T) => void
  let reject!: (reason: unknown) => void
  const promise = new Promise<T>((res, rej) => {
    resolve = res
    reject = rej
  })
  return { promise, resolve, reject }
}

type Methods<T> = { [K in keyof T]?: T[K] }
/** The methods of each provider a test fakes; the rest fail when called. */
export type FakeProviders = { [K in keyof DataProviders]?: Methods<DataProviders[K]> }

/** Providers whose unfaked methods throw, so a test never talks to data it did not set up. */
export function fakeProviders(fakes: FakeProviders = {}): DataProviders {
  return new Proxy({} as DataProviders, {
    get: (_target, group: string) =>
      new Proxy({}, {
        get: (_t, method: string) => {
          const fake = (fakes as Record<string, Record<string, unknown> | undefined>)[group]?.[method]
          if (fake) return fake
          // A rejection, like a failing request, so queries show their error state.
          return () => Promise.reject(new Error(`providers.${group}.${method} was called but the test did not fake it`))
        },
      }),
  })
}

export interface SessionOptions {
  role?: ClusterRole
  /** The cluster is flagged read-only. */
  readOnly?: boolean
  impersonation?: SessionImpersonation
}

function permissionsFor(role: ClusterRole, readOnly: boolean): SessionPermissions {
  const writer = (role === 'admin' || role === 'operator') && !readOnly
  return { role, canRead: true, canWrite: writer, canExec: writer, isAdmin: role === 'admin', readOnly }
}

/** Stores what boot stores from /api/info: the signed-in user's permissions on the active cluster. */
export function setSession({ role = 'admin', readOnly = false, impersonation }: SessionOptions = {}): void {
  setDataMode({
    mode: 'mock',
    context: 'test',
    role: role === 'admin' ? 'admin' : 'user',
    permissions: permissionsFor(role, readOnly),
    impersonation,
  })
}

// Every plugin's English strings, as the plugin registry registers them at boot.
const pluginBundles = import.meta.glob('/src/plugins/*/locales/en.json', { eager: true, import: 'default' })
for (const [path, bundle] of Object.entries(pluginBundles)) {
  const id = /\/plugins\/([^/]+)\//.exec(path)?.[1]
  if (id && bundle && typeof bundle === 'object') registerTranslations(id, { en: bundle })
}

/** Zustand stores holding state a test can change; add a store here when a test needs it clean. */
const resetStores = [useLayoutStore, useSettingsStore, useDisplayStore].map(
  (store) => () => (store as StoreApi<unknown>).setState(store.getInitialState(), true),
)

/** Puts everything a previous test left behind back: stores, storage, mocks, language, session. */
export function resetTestEnvironment(): void {
  for (const reset of resetStores) reset()
  localStorage.clear()
  vi.restoreAllMocks()
  void i18n.changeLanguage('en')
  setSession()
}

export interface RenderOptions extends SessionOptions {
  providers?: FakeProviders
}

export interface AppRender extends RenderResult {
  user: ReturnType<typeof userEvent.setup>
}

/** Renders `ui` inside the data providers and the session of the test. */
export function renderWithApp(ui: ReactElement, { providers, ...session }: RenderOptions = {}): AppRender {
  setSession(session)
  const user = userEvent.setup()
  const value = fakeProviders(providers)
  // A wrapper (not an element around `ui`) keeps the tree stable across rerender().
  const wrapper = ({ children }: { children: ReactNode }) => <DataContext.Provider value={value}>{children}</DataContext.Provider>
  const result = render(ui, { wrapper })
  return { ...result, user }
}

/** Lets pending promise callbacks and the renders they cause run. */
export async function flush(): Promise<void> {
  await act(async () => {})
}
