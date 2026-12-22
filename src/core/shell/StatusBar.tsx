import { useTranslation } from 'react-i18next'
import { PLATFORM_NS } from '@/core/locales'
import { PluginBoundary, type PluginFailure } from '@/core/plugin/PluginBoundary'
import { registry } from '@/core/plugin/registry'
import type { Contributed, StatusBarItemContribution } from '@/core/plugin/types'
import { Icon } from '@/shared/Icon'
import { useRegistryRevision } from '@/core/plugin/useRegistry'
import { ClusterItem } from './status/ClusterItem'
import { NamespaceItem } from './status/NamespaceItem'
import { ImpersonationItem } from './status/ImpersonationItem'
import { ReadOnlyItem } from './status/ReadOnlyItem'
import { LiveItem } from './status/LiveItem'
import { DataSourceItem, UserItem, VersionItem } from './status/SessionItems'
import './StatusBar.css'

/** A status bar item that threw: a warning marker; a click tries it again. */
function FailedItem({ name, message, retry }: PluginFailure) {
  const { t } = useTranslation(PLATFORM_NS)
  return (
    <button
      type="button"
      className="status-bar__item status-bar__item--button status-bar__item--failed"
      aria-label={t('plugins.render.title', { name })}
      title={t('plugins.render.itemHint', { name, message })}
      onClick={retry}
    >
      <Icon name="warning" size={13} />
    </button>
  )
}

/** A plugin's status bar item; if it throws, only it is replaced by a warning marker. */
function PluginItem({ item }: { item: Contributed<StatusBarItemContribution> }) {
  const Item = item.component
  return (
    <PluginBoundary
      pluginId={item.pluginId}
      kind="statusBarItem"
      contributionId={item.id}
      fallback={(failure) => <FailedItem {...failure} />}
    >
      <Item />
    </PluginBoundary>
  )
}

/**
 * Bottom status bar: the active cluster (coloured by environment), a
 * read-only marker and the namespace filter on the left; plugin items, live
 * updates, the data source (demo mode), the version and the user menu on
 * the right.
 */
export function StatusBar() {
  const { t } = useTranslation(PLATFORM_NS)
  // Plugin items follow plugins being enabled or disabled.
  useRegistryRevision()

  return (
    <footer className="status-bar" aria-label={t('statusBar.label')}>
      <div className="status-bar__side">
        <ClusterItem />
        <ReadOnlyItem />
        <ImpersonationItem />
        <NamespaceItem />
        {registry.statusBarItems('left').map((item) => (
          <PluginItem key={`${item.pluginId}/${item.id}`} item={item} />
        ))}
      </div>
      <div className="status-bar__side">
        {registry.statusBarItems('right').map((item) => (
          <PluginItem key={`${item.pluginId}/${item.id}`} item={item} />
        ))}
        <LiveItem />
        <DataSourceItem />
        <VersionItem />
        <UserItem />
      </div>
    </footer>
  )
}
