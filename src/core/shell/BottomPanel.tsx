import clsx from 'clsx'
import { useTranslation } from 'react-i18next'
import { PluginBoundary } from '@/core/plugin/PluginBoundary'
import { registry } from '@/core/plugin/registry'
import { useRegistryRevision } from '@/core/plugin/useRegistry'
import { PANEL_MAX, PANEL_MIN, useLayoutStore } from '@/core/store/layoutStore'
import { useManifestText } from '@/i18n'
import { Icon } from '@/shared/Icon'
import { ResizeHandle } from '@/shared/ResizeHandle'
import './BottomPanel.css'

export function BottomPanel() {
  // Plugins register and get enabled/disabled at runtime; re-render on every change.
  useRegistryRevision()
  const { t } = useTranslation()
  const manifestText = useManifestText()
  const activePanelTabId = useLayoutStore((s) => s.activePanelTabId)
  const panelMaximized = useLayoutStore((s) => s.panelMaximized)
  const setActivePanelTab = useLayoutStore((s) => s.setActivePanelTab)
  const togglePanel = useLayoutStore((s) => s.togglePanel)
  const togglePanelMaximized = useLayoutStore((s) => s.togglePanelMaximized)

  const tabs = registry.bottomPanelTabs()
  const active = tabs.find((x) => x.id === activePanelTabId) ?? tabs[0]
  const ActiveComponent = active?.component

  return (
    <div className="bottom-panel">
      <PanelResizeHandle />
      <div className="bottom-panel__header">
        <div className="bottom-panel__tabs">
          {tabs.map((tab) => (
            <button
              key={tab.id}
              className={clsx(
                'bottom-panel__tab',
                tab.id === active?.id && 'bottom-panel__tab--active',
              )}
              onClick={() => setActivePanelTab(tab.id)}
            >
              {manifestText(tab.pluginId, tab.title)}
            </button>
          ))}
        </div>
        <div className="bottom-panel__actions">
          <button
            className="bottom-panel__action"
            title={panelMaximized ? t('shell.panel.restore') : t('shell.panel.maximize')}
            onClick={togglePanelMaximized}
          >
            <Icon name={panelMaximized ? 'chevron-down' : 'chevron-up'} size={16} />
          </button>
          <button className="bottom-panel__action" title={t('shell.panel.close')} onClick={togglePanel}>
            <Icon name="close" size={16} />
          </button>
        </div>
      </div>
      <div className="bottom-panel__content">
        {active && ActiveComponent && (
          <PluginBoundary pluginId={active.pluginId} kind="panel" contributionId={active.id} resetKey={active.id}>
            <ActiveComponent />
          </PluginBoundary>
        )}
      </div>
    </div>
  )
}

/** Its own component, so a resize does not render the panel view again. */
function PanelResizeHandle() {
  const { t } = useTranslation()
  const height = useLayoutStore((s) => s.panelHeight)
  return (
    <ResizeHandle
      orientation="horizontal"
      label={t('shell.resize.panel')}
      value={height}
      min={PANEL_MIN}
      max={PANEL_MAX}
      onResize={(delta) => {
        const s = useLayoutStore.getState()
        s.setPanelHeight(s.panelHeight - delta)
      }}
    />
  )
}
