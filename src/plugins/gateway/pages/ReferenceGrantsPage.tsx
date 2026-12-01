import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'
import { usePluginQuery } from '@/data/pluginData'
import { Page } from '@/shared/Page'
import { Table, type Column } from '@/shared/Table'
import { QueryBody } from '../components/QueryBody'
import { gatewayData } from '../data'
import type { ReferenceGrant } from '../data/types'
import { NS } from '../i18n'
import { groupKind, topicOf } from '../model/text'
import { openYaml } from '../tabs'
import { ReloadButton } from './ReloadButton'
import { apiVersionOf, useKinds } from './useKinds'
import { useNamespace } from './useNamespace'
import '@/shared/tabPage.css'
import '../gateway.css'

/** ReferenceGrants: which objects of other namespaces may reference objects of theirs. */
export function ReferenceGrantsPage() {
  const { t } = useTranslation(NS)
  const ns = useNamespace()
  const kinds = useKinds()
  const query = usePluginQuery(() => gatewayData().listReferenceGrants(ns), [ns], { topics: [topicOf('referencegrants')], namespace: ns })
  const columns = useMemo<Column<ReferenceGrant>[]>(
    () => [
      { key: 'name', header: t('columns.name'), render: (g) => g.name, sortValue: (g) => g.name },
      { key: 'namespace', header: t('columns.namespace'), render: (g) => g.namespace, sortValue: (g) => g.namespace },
      {
        key: 'from',
        header: t('columns.from'),
        render: (g) => (
          <ul className="gateway-list">
            {g.from.map((f, i) => <li key={i} className="gateway-mono">{t('grants.fromItem', { kind: groupKind(f.group, f.kind), namespace: f.namespace })}</li>)}
          </ul>
        ),
      },
      {
        key: 'to',
        header: t('columns.to'),
        render: (g) => (
          <ul className="gateway-list">
            {g.to.map((x, i) => <li key={i} className="gateway-mono">{groupKind(x.group, x.kind)}{x.name ? `/${x.name}` : ''}</li>)}
          </ul>
        ),
      },
      { key: 'age', header: t('columns.age'), render: (g) => g.age },
    ],
    [t],
  )
  return (
    <Page title={t('grants.title')} className="gateway-wide" actions={<ReloadButton />}>
      <QueryBody query={query} unavailable={t('grants.unavailable')} loading={t('grants.loading')} empty={t('grants.empty')} emptyIcon="pass">
        {(rows) => (
          <Table columns={columns} rows={rows} rowKey={(g) => `${g.namespace}/${g.name}`}
            onRowClick={(g) => openYaml(apiVersionOf(kinds.data, 'referencegrants'), 'ReferenceGrant', g.namespace, g.name)} />
        )}
      </QueryBody>
    </Page>
  )
}
