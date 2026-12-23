import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'
import { usePluginQuery } from '@/data/pluginData'
import { Page } from '@/shared/Page'
import { Table, type Column } from '@/shared/Table'
import { QueryBody } from '../components/QueryBody'
import { StatusBadge } from '../components/StatusBadge'
import { gatewayData } from '../data'
import type { GatewayClass } from '../data/types'
import { NS } from '../i18n'
import { topicOf } from '../model/text'
import { openYaml } from '../tabs'
import { ReloadButton } from './ReloadButton'
import { apiVersionOf, useKinds } from './useKinds'
import '@/shared/tabPage.css'
import '../gateway.css'

/** GatewayClasses: their controller, acceptance and the Gateways using them. */
export function GatewayClassesPage() {
  const { t } = useTranslation(NS)
  const query = usePluginQuery(() => gatewayData().listGatewayClasses(), [], {
    topics: [topicOf('gatewayclasses'), topicOf('gateways')],
  })
  const kinds = useKinds()
  const columns = useMemo<Column<GatewayClass>[]>(
    () => [
      { key: 'name', header: t('columns.name'), render: (c) => c.name, sortValue: (c) => c.name },
      { key: 'controller', header: t('columns.controller'), render: (c) => <span className="gateway-mono">{c.controller}</span> },
      { key: 'accepted', header: t('columns.accepted'), render: (c) => <StatusBadge status={c.accepted} kind="accepted" /> },
      {
        key: 'gateways',
        header: t('columns.gateways'),
        render: (c) =>
          c.gateways === null ? <span className="gateway-muted" title={t('classes.gatewaysUnknownHint')}>{t('classes.gatewaysUnknown')}</span> : String(c.gateways),
        sortValue: (c) => c.gateways ?? -1,
      },
      { key: 'description', header: t('columns.description'), render: (c) => c.description || '—' },
      { key: 'age', header: t('columns.age'), render: (c) => c.age },
    ],
    [t],
  )
  return (
    <Page title={t('classes.title')} className="gateway-wide" actions={<ReloadButton />}>
      <QueryBody query={query} unavailable={t('classes.unavailable')} loading={t('classes.loading')} empty={t('classes.empty')} emptyIcon="symbol-class">
        {(rows) => (
          <Table
            columns={columns}
            rows={rows}
            rowKey={(c) => c.name}
            onRowClick={(c) => openYaml(apiVersionOf(kinds.data, 'gatewayclasses'), 'GatewayClass', '', c.name)}
          />
        )}
      </QueryBody>
    </Page>
  )
}
