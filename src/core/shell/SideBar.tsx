import { PluginBoundary } from '@/core/plugin/PluginBoundary'
import { registry } from '@/core/plugin/registry'
import { useRegistryRevision } from '@/core/plugin/useRegistry'
import { useTranslation } from 'react-i18next'
import { SIDEBAR_MAX, SIDEBAR_MIN, useLayoutStore } from '@/core/store/layoutStore'
import { useManifestText } from '@/i18n'
import { ResizeHandle } from '@/shared/ResizeHandle'
import './SideBar.css'

export function SideBar() {
  // Plugins register and get enabled/disabled at runtime; re-render on every change.
  useRegistryRevision()
  const manifestText = useManifestText()
  const activePluginId = useLayoutStore((s) => s.activePluginId)

  const view = registry.sidebarFor(activePluginId)
  if (!view) return null
  const View = view.component

  return (
    <div className="sidebar">
      {/* Uppercased in CSS, which follows <html lang> (Turkish i → İ). */}
      <div className="sidebar__header">{manifestText(activePluginId, view.title)}</div>
      <div className="sidebar__content">
        <PluginBoundary pluginId={activePluginId} kind="sidebar" contributionId={view.id} resetKey={activePluginId}>
          <View />
        </PluginBoundary>
      </div>
      <SidebarResizeHandle />
    </div>
  )
}

/** Its own component, so a resize does not render the sidebar view again. */
function SidebarResizeHandle() {
  const { t } = useTranslation()
  const width = useLayoutStore((s) => s.sidebarWidth)
  return (
    <ResizeHandle
      orientation="vertical"
      label={t('shell.resize.sidebar')}
      value={width}
      min={SIDEBAR_MIN}
      max={SIDEBAR_MAX}
      onResize={(delta) => {
        const s = useLayoutStore.getState()
        s.setSidebarWidth(s.sidebarWidth + delta)
      }}
    />
  )
}
