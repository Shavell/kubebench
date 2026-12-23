import { act, screen, waitFor, within } from '@testing-library/react'
import { beforeEach, expect, it, vi } from 'vitest'
import { BottomPanel } from '@/core/shell/BottomPanel'
import { EditorArea } from '@/core/shell/EditorArea'
import { SideBar } from '@/core/shell/SideBar'
import { StatusBar } from '@/core/shell/StatusBar'
import { WorkbenchBoundary } from '@/core/shell/WorkbenchBoundary'
import { useLayoutStore } from '@/core/store/layoutStore'
import type { ServerPlugin } from '@/data/types'
import { extensionsPlugin } from '@/plugins/extensions/manifest'
import { renderWithApp } from '@/test/render'
import { usePluginStatusStore } from '@/core/plugin/pluginStatusStore'
import { registry } from '@/core/plugin/registry'
import type { PluginManifest } from '@/core/plugin/types'

// The registry is a module singleton: every test registers plugins of its own.
let serial = 0
const uniqueId = (name: string) => `${name}-${++serial}`

function external(id: string): ServerPlugin {
  return {
    id,
    name: id,
    version: '1.0.0',
    description: '',
    category: 'tools',
    builtin: false,
    external: true,
    enabled: true,
    entry: `/plugins/${id}/index.js`,
    status: { available: true },
  }
}

/** Registers an external plugin that an administrator enabled, as boot does after its script ran. */
function registerExternal(manifest: Omit<PluginManifest, 'name'>): string {
  registry.register({ name: manifest.id, ...manifest }, 'external')
  usePluginStatusStore.setState((s) => ({
    serverPlugins: { ...s.serverPlugins, [manifest.id]: external(manifest.id) },
    settings: { ...s.settings, [manifest.id]: { enabled: true } },
  }))
  return manifest.id
}

function Boom(): never {
  throw new Error('kaboom')
}

beforeEach(() => {
  usePluginStatusStore.setState(usePluginStatusStore.getInitialState(), true)
  usePluginStatusStore.setState({ loaded: true, assumeAvailable: true })
  if (!registry.get(extensionsPlugin.id)) registry.register(extensionsPlugin)
  // React reports every caught render error on the console.
  vi.spyOn(console, 'error').mockImplementation(() => {})
})

it('keeps the workbench and Extensions usable when a status bar item throws', async () => {
  const id = registerExternal({
    id: uniqueId('crashy'),
    statusBarItems: [{ id: 'clock', alignment: 'right', component: Boom }],
  })
  const setPluginEnabled = vi.fn(async () => {})
  useLayoutStore.setState({ activePluginId: 'extensions' })
  const { user } = renderWithApp(<><SideBar /><EditorArea /><StatusBar /></>, {
    providers: { plugins: { setPluginEnabled } },
  })

  // The rest of the status bar and the Extensions view still render.
  const marker = screen.getByRole('button', { name: `${id} stopped with an error` })
  expect(screen.getByTitle('About KubeBench')).toBeTruthy()
  const row = screen.getByRole('button', { name: new RegExp(`^${id}.*Render error`) })
  expect(within(row).getByText('Render error')).toBeTruthy()

  await user.click(row)
  const detail = await screen.findByText('kaboom', { exact: false })
  expect(detail.textContent).toContain('Status bar item "clock"')
  await user.click(screen.getByRole('button', { name: 'Disable' }))
  await user.click(within(screen.getByRole('alertdialog')).getByRole('button', { name: 'Disable' }))
  expect(setPluginEnabled).toHaveBeenCalledWith(id, false)
  await waitFor(() => expect(marker.isConnected).toBe(false))
})

it('shows the error in the contribution area and recovers on Retry once the cause is gone', async () => {
  let broken = true
  function Flaky() {
    if (broken) throw new Error('not ready')
    return <div>panel body</div>
  }
  const id = registerExternal({
    id: uniqueId('flaky'),
    bottomPanelTabs: [{ id: 'flaky-panel', title: 'Flaky', component: Flaky, order: -100 }],
  })
  useLayoutStore.setState({ activePanelTabId: 'flaky-panel' })
  const { user } = renderWithApp(<BottomPanel />)

  expect(screen.getByText(`${id} stopped with an error`)).toBeTruthy()
  expect(screen.getByText('not ready')).toBeTruthy()
  expect(usePluginStatusStore.getState().renderErrors[id]).toMatchObject({ message: 'not ready' })

  broken = false
  await user.click(screen.getByRole('button', { name: 'Retry' }))
  expect(screen.getByText('panel body')).toBeTruthy()
  expect(usePluginStatusStore.getState().renderErrors[id]).toBeUndefined()
})

it('clears the error view when another view or tab is shown', async () => {
  const crashing = registerExternal({
    id: uniqueId('crash-view'),
    activityBar: { icon: 'bug', tooltip: 'Crash' },
    sidebar: { id: 'crash-side', title: 'Crash', component: Boom },
    tabRenderers: [{ kind: 'crash-tab', component: Boom }],
  })
  const calm = registerExternal({
    id: uniqueId('calm-view'),
    activityBar: { icon: 'smiley', tooltip: 'Calm' },
    sidebar: { id: 'calm-side', title: 'Calm', component: () => <div>calm side</div> },
    tabRenderers: [{ kind: 'calm-tab', component: () => <div>calm tab</div> }],
  })
  useLayoutStore.setState({ activePluginId: crashing })
  renderWithApp(<><SideBar /><EditorArea /></>)
  expect(screen.getByText(`${crashing} stopped with an error`)).toBeTruthy()

  act(() => useLayoutStore.getState().setActivePlugin(calm))
  expect(screen.getByText('calm side')).toBeTruthy()
  expect(screen.queryByText(`${crashing} stopped with an error`)).toBeNull()

  act(() => useLayoutStore.getState().openTab({ id: 'one', title: 'One', kind: 'crash-tab' }))
  expect(screen.getByText(`${crashing} stopped with an error`)).toBeTruthy()
  act(() => useLayoutStore.getState().openTab({ id: 'two', title: 'Two', kind: 'calm-tab' }))
  expect(screen.getByText('calm tab')).toBeTruthy()
  expect(screen.queryByText(`${crashing} stopped with an error`)).toBeNull()
})

it('offers Extensions and turning external plugins off when the whole workbench fails', async () => {
  let crash = true
  function Workbench() {
    if (crash) throw new Error('shell failed')
    return <div>workbench</div>
  }
  const loaded = registerExternal({ id: uniqueId('loaded') })
  const builtin = uniqueId('builtin')
  usePluginStatusStore.setState((s) => ({
    serverPlugins: { ...s.serverPlugins, [builtin]: { ...external(builtin), builtin: true, external: false, entry: '' } },
  }))
  const setPluginEnabled = vi.fn(async () => {
    crash = false
  })
  const { user } = renderWithApp(<WorkbenchBoundary><Workbench /></WorkbenchBoundary>, {
    providers: { plugins: { setPluginEnabled } },
  })

  expect(screen.getByRole('alert').textContent).toContain('shell failed')
  await user.click(screen.getByRole('button', { name: 'Turn off external plugins' }))
  expect(setPluginEnabled).toHaveBeenCalledWith(loaded, false)
  expect(setPluginEnabled).not.toHaveBeenCalledWith(builtin, false)
  expect(await screen.findByText('workbench')).toBeTruthy()
})

it('opens Extensions from the failure screen, and only admins may turn plugins off', async () => {
  let crash = true
  function Workbench() {
    if (crash) throw new Error('shell failed')
    return <div>workbench</div>
  }
  registerExternal({ id: uniqueId('loaded') })
  const { user } = renderWithApp(<WorkbenchBoundary><Workbench /></WorkbenchBoundary>, { role: 'operator' })

  expect(screen.queryByRole('button', { name: 'Turn off external plugins' })).toBeNull()
  crash = false
  await user.click(screen.getByRole('button', { name: 'Open Extensions' }))
  expect(screen.getByText('workbench')).toBeTruthy()
  expect(useLayoutStore.getState()).toMatchObject({ activePluginId: 'extensions', sidebarCollapsed: false })
})
