import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import type { TabDescriptor } from '@/core/plugin/types'
import { usePluginQuery } from '@/data/pluginData'
import { ListFilterBar } from '@/shared/ListFilterBar'
import { Page } from '@/shared/Page'
import { Table, type Column } from '@/shared/Table'
import { BackendList } from '../components/BackendList'
import { ParentList } from '../components/ParentList'
import { QueryBody } from '../components/QueryBody'
import { StatusBadge } from '../components/StatusBadge'
import { gatewayData } from '../data'
import type { GatewayRoute } from '../data/types'
import { NS } from '../i18n'
import { topicOf } from '../model/text'
import { openRoute } from '../tabs'
import { ReloadButton } from './ReloadButton'
import { useKinds } from './useKinds'
import { useNamespace } from './useNamespace'
import '@/shared/tabPage.css'
import '../gateway.css'

/** Routes of one route resource (tab prop `resource`) or of every served route kind. */
export function RoutesPage({ tab }: { tab: TabDescriptor }) {
  const { t } = useTranslation(NS)
  const resource = tab.props?.resource as string | undefined
  const ns = useNamespace()
  const [search, setSearch] = useState('')
  const kinds = useKinds()
  const watched = resource ? [resource] : (kinds.data ?? []).filter((k) => k.route).map((k) => k.resource)
  const query = usePluginQuery(() => gatewayData().listRoutes(ns, resource), [ns, resource], {
    topics: [...watched.map(topicOf), 'services'],
    namespace: ns,
  })

  const columns = useMemo<Column<GatewayRoute>[]>(() => {
    const all: (Column<GatewayRoute> | false)[] = [
      !resource && { key: 'kind', header: t('columns.kind'), render: (r) => r.kind, sortValue: (r) => r.kind },
      { key: 'name', header: t('columns.name'), render: (r) => r.name, sortValue: (r) => r.name },
      { key: 'namespace', header: t('columns.namespace'), render: (r) => r.namespace, sortValue: (r) => r.namespace },
      { key: 'hostnames', header: t('columns.hostnames'), render: (r) => <span className="gateway-mono">{r.hostnames.join(', ') || '*'}</span> },
      { key: 'parents', header: t('columns.parents'), render: (r) => <ParentList parents={r.parents} /> },
      { key: 'accepted', header: t('columns.accepted'), render: (r) => <StatusBadge status={r.accepted} kind="accepted" />, sortValue: (r) => r.accepted },
      { key: 'rules', header: t('columns.rules'), render: (r) => String(r.rules.length), sortValue: (r) => r.rules.length },
      { key: 'backends', header: t('columns.backends'), render: (r) => <BackendList backends={r.rules.flatMap((rule) => rule.backends)} /> },
      { key: 'age', header: t('columns.age'), render: (r) => r.age },
    ]
    return all.filter((c): c is Column<GatewayRoute> => c !== false)
  }, [t, resource])

  const needle = search.trim().toLowerCase()
  const filtered = useMemo(
    () => ({
      ...query,
      data: query.data?.filter((r) => !needle || `${r.namespace}/${r.name} ${r.kind} ${r.hostnames.join(' ')}`.toLowerCase().includes(needle)) ?? null,
    }),
    [query, needle],
  )

  return (
    <Page
      title={resource ? t(`routes.titles.${resource}`) : t('routes.title')}
      className="gateway-wide"
      actions={
        <>
          <ListFilterBar
            search={search}
            onSearch={setSearch}
            summary={query.data ? t('summary', { shown: filtered.data?.length ?? 0, total: query.data.length }) : undefined}
          />
          <ReloadButton />
        </>
      }
    >
      <QueryBody query={filtered} unavailable={t('routes.unavailable')} loading={t('routes.loading')} empty={needle ? t('noMatch') : t('routes.empty')} emptyIcon="arrow-swap">
        {(rows) => (
          <Table columns={columns} rows={rows} rowKey={(r) => `${r.resource}/${r.namespace}/${r.name}`}
            onRowClick={(r) => openRoute(r.resource, r.namespace, r.name)} />
        )}
      </QueryBody>
    </Page>
  )
}
