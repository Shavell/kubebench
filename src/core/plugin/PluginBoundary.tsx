import { Component, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { PLATFORM_NS } from '@/core/locales'
import { errorMessage } from '@/data/apiClient'
import { useManifestText } from '@/i18n'
import { Unavailable } from '@/shared/Unavailable'
import { usePluginStatusStore } from './pluginStatusStore'
import { registry } from './registry'

/** The kinds of contributions the shell renders from plugin components. */
export type ContributionKind = 'sidebar' | 'tab' | 'panel' | 'statusBarItem' | 'settingsSection' | 'resourceBadge'

/** What a fallback gets: who failed, why, and how to try again. */
export interface PluginFailure {
  /** The plugin's display name, translated. */
  name: string
  message: string
  retry: () => void
}

interface PluginBoundaryProps {
  pluginId: string
  kind: ContributionKind
  /** The contribution's id (a tab's kind for tab renderers). */
  contributionId: string
  /** A new value clears a shown error, e.g. the id of the tab or view now shown. */
  resetKey?: string
  /** A smaller fallback than the default panel, e.g. for status bar items. */
  fallback?: (failure: PluginFailure) => ReactNode
  children: ReactNode
}

interface PluginBoundaryState {
  failed: boolean
  error: unknown
  resetKey?: string
}

/**
 * Renders one plugin contribution (a view, tab page, panel, status bar
 * item, settings section). When it throws while rendering, only its own
 * area shows the error with Retry; the rest of the workbench keeps working
 * and Extensions lists the failure, so the plugin can still be turned off.
 */
export class PluginBoundary extends Component<PluginBoundaryProps, PluginBoundaryState> {
  state: PluginBoundaryState = { failed: false, error: null, resetKey: this.props.resetKey }

  static getDerivedStateFromError(error: unknown): Partial<PluginBoundaryState> {
    return { failed: true, error }
  }

  static getDerivedStateFromProps(props: PluginBoundaryProps, state: PluginBoundaryState): Partial<PluginBoundaryState> | null {
    // Another tab or view now: its content gets a fresh start.
    if (props.resetKey === state.resetKey) return null
    return { failed: false, error: null, resetKey: props.resetKey }
  }

  componentDidCatch(error: unknown): void {
    usePluginStatusStore.getState().setRenderError(this.props.pluginId, {
      contribution: `${this.props.kind}:${this.props.contributionId}`,
      message: errorMessage(error),
    })
  }

  private retry = () => {
    usePluginStatusStore.getState().setRenderError(this.props.pluginId, null)
    this.setState({ failed: false, error: null })
  }

  render() {
    if (!this.state.failed) return this.props.children
    return (
      <PluginFailed
        pluginId={this.props.pluginId}
        error={this.state.error}
        retry={this.retry}
        fallback={this.props.fallback}
      />
    )
  }
}

function PluginFailed({
  pluginId,
  error,
  retry,
  fallback,
}: {
  pluginId: string
  error: unknown
  retry: () => void
  fallback?: (failure: PluginFailure) => ReactNode
}) {
  const { t } = useTranslation(PLATFORM_NS)
  const text = useManifestText()
  const manifest = registry.get(pluginId)
  const name = manifest ? text(pluginId, manifest.name) : pluginId
  const message = errorMessage(error)
  if (fallback) return fallback({ name, message, retry })
  return (
    <Unavailable
      compact
      icon="warning"
      title={t('plugins.render.title', { name })}
      hint={t('plugins.render.hint', { name })}
      reason={message}
      onRetry={retry}
    />
  )
}
