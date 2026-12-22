import { Component, useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { PLATFORM_NS } from '@/core/locales'
import { usePermission } from '@/core/permissions'
import { usePluginStatusStore } from '@/core/plugin/pluginStatusStore'
import { registry } from '@/core/plugin/registry'
import { useLayoutStore } from '@/core/store/layoutStore'
import { errorMessage } from '@/data/apiClient'
import { useProviders } from '@/data/DataContext'
import { Button } from '@/shared/Button'
import { Icon } from '@/shared/Icon'
import { notify } from '@/shared/notify'
import './fullscreen.css'

/** Id of the core plugin that lists and toggles plugins. */
const EXTENSIONS_ID = 'extensions'

/** The workbench's last line of defence: an error outside every plugin boundary. */
export class WorkbenchBoundary extends Component<{ children: ReactNode }, { failed: boolean; error: unknown; attempt: number }> {
  state = { failed: false, error: null as unknown, attempt: 0 }

  static getDerivedStateFromError(error: unknown) {
    return { failed: true, error }
  }

  private reset = () => this.setState((s) => ({ failed: false, error: null, attempt: s.attempt + 1 }))

  render() {
    if (!this.state.failed) return this.props.children
    return <WorkbenchFailed key={this.state.attempt} error={this.state.error} onReset={this.reset} />
  }
}

/** External plugins that are turned on, loaded or not. */
function enabledExternalPlugins(): string[] {
  const { serverPlugins } = usePluginStatusStore.getState()
  return Object.values(serverPlugins)
    .filter((p) => p.external && registry.status(p.id).enabled)
    .map((p) => p.id)
}

/**
 * Shown instead of the workbench when it failed to render. Offers to try
 * again, to open Extensions (where a failing plugin can be turned off) and,
 * for administrators, to turn off every external plugin at once.
 */
function WorkbenchFailed({ error, onReset }: { error: unknown; onReset: () => void }) {
  const { t } = useTranslation(PLATFORM_NS)
  const { plugins } = useProviders()
  const admin = usePermission('admin')
  const [busy, setBusy] = useState(false)
  const externals = enabledExternalPlugins()

  const openExtensions = () => {
    useLayoutStore.setState({ activePluginId: EXTENSIONS_ID, sidebarCollapsed: false })
    onReset()
  }

  const turnOffExternals = async () => {
    setBusy(true)
    try {
      const store = usePluginStatusStore.getState()
      for (const id of externals) await store.setEnabled(plugins, id, false)
      onReset()
    } catch (err) {
      setBusy(false)
      notify.error(err)
    }
  }

  return (
    <main className="kb-fullscreen">
      <div className="kb-fullscreen__card" role="alert">
        <div className="kb-fullscreen__brand">
          <Icon name="error" size={36} />
          <h1 className="kb-fullscreen__title">{t('workbenchFailed.title')}</h1>
          <p className="kb-fullscreen__text">
            {externals.length > 0 ? t('workbenchFailed.hintExternal') : t('workbenchFailed.hint')}
          </p>
        </div>
        <div className="kb-fullscreen__detail">{errorMessage(error)}</div>
        <div className="kb-fullscreen__actions">
          <Button icon="refresh" onClick={onReset}>
            {t('workbenchFailed.retry')}
          </Button>
          <Button variant="secondary" icon="extensions" onClick={openExtensions}>
            {t('workbenchFailed.openExtensions')}
          </Button>
          {admin.allowed && externals.length > 0 && (
            <Button variant="secondary" icon="circle-slash" busy={busy} onClick={() => void turnOffExternals()}>
              {t('workbenchFailed.turnOffExternal')}
            </Button>
          )}
        </div>
      </div>
    </main>
  )
}
