import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { usePluginQuery } from '@/data/pluginData'
import { ListFilterBar } from '@/shared/ListFilterBar'
import { Page } from '@/shared/Page'
import { Table, type Column } from '@/shared/Table'
import { QueryBody } from '../components/QueryBody'
import { StatusBadge } from '../components/StatusBadge'
import { gatewayData } from '../data'
import type { Gateway } from '../data/types'
import { NS } from '../i18n'
import { openGateway } from '../tabs'
import { ReloadButton } from './ReloadButton'
import { topicsWithRoutes, useKinds } from './useKinds'
import { useNamespace } from './useNamespace'
import '@/shared/tabPage.css'
import '../gateway.css'

const listenerText = (g: Gateway) => g.listeners.map((l) => `${l.protocol}:${l.port}`).join(', ') || '—'

/** Gateways of the selected namespace: class, addresses, listeners, status and routes. */
export function GatewaysPage() {
  const { t } = useTranslation(NS)
  const ns = useNamespace()
  const [search, setSearch] = useState('')
  const kinds = useKinds()
  // Routes of any namespace count, so their changes are watched everywhere.
  const query = usePluginQuery(() => gatewayData().listGateways(ns), [ns], { topics: topicsWithRoutes(kinds.data, ['gateways']) })

  const columns = useMemo<Column<Gateway>[]>(
    () => [
      { key: 'name', header: t('columns.name'), render: (g) => g.name, sortValue: (g) => g.name },
      { key: 'namespace', header: t('columns.namespace'), render: (g) => g.namespace, sortValue: (g) => g.namespace },
      { key: 'class', header: t('columns.class'), render: (g) => g.class },
      { key: 'addresses', header: t('columns.addresses'), render: (g) => <span className="gateway-mono">{g.addresses.join(', ') || '—'}</span> },
      { key: 'listeners', header: t('columns.listeners'), render: (g) => <span className="gateway-mono">{listenerText(g)}</span> },
      {
        key: 'programmed',
        header: t('columns.programmed'),
        render: (g) => <StatusBadge status={g.programmed} kind="programmed" title={g.conditions.find((c) => c.type === 'Programmed')?.message} />,
        sortValue: (g) => g.programmed,
      },
      {
        key: 'routes',
        header: t('columns.routes'),
        render: (g) => <span title={t('gateways.routesHint')}>{t('gateways.routes', { attached: g.attachedRoutes, total: g.routes })}</span>,
        sortValue: (g) => g.routes,
      },
      { key: 'age', header: t('columns.age'), render: (g) => g.age },
    ],
    [t],
  )

  const needle = search.trim().toLowerCase()
  const filtered = useMemo(
    () => ({ ...query, data: query.data?.filter((g) => !needle || `${g.namespace}/${g.name} ${g.class}`.toLowerCase().includes(needle)) ?? null }),
    [query, needle],
  )

  return (
    <Page
      title={t('gateways.title')}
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
      <QueryBody query={filtered} unavailable={t('gateways.unavailable')} loading={t('gateways.loading')} empty={needle ? t('noMatch') : t('gateways.empty')} emptyIcon="radio-tower">
        {(rows) => <Table columns={columns} rows={rows} rowKey={(g) => `${g.namespace}/${g.name}`} onRowClick={(g) => openGateway(g.namespace, g.name)} />}
      </QueryBody>
    </Page>
  )
}
