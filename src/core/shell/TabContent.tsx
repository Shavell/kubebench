import { PluginBoundary } from '@/core/plugin/PluginBoundary'
import { registry } from '@/core/plugin/registry'
import type { TabDescriptor } from '@/core/plugin/types'

/**
 * The page of a tab, rendered by the component its plugin registered for
 * the tab's kind (nothing while no active plugin renders that kind). A
 * page that throws shows the error in the tab; the workbench keeps working.
 */
export function TabContent({ tab }: { tab: TabDescriptor }) {
  const renderer = registry.tabRenderer(tab.kind)
  if (!renderer) return null
  // The renderer is looked up, not created: plugins register module-level
  // components, so the same kind always yields the same component and its
  // state survives re-renders. The rule cannot see through the registry.
  const Renderer = renderer.component
  return (
    <PluginBoundary pluginId={renderer.pluginId} kind="tab" contributionId={tab.kind} resetKey={tab.id}>
      {/* oxlint-disable-next-line react/static-components */}
      <Renderer tab={tab} />
    </PluginBoundary>
  )
}
