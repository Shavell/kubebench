import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'
import { usePluginQuery } from '@/data/pluginData'
import { Page } from '@/shared/Page'
import { Table, type Column } from '@/shared/Table'
import { ParentList } from '../components/ParentList'
import { QueryBody } from '../components/QueryBody'
import { StatusBadge } from '../components/StatusBadge'
import { gatewayData } from '../data'
import type { BackendTLSPolicy } from '../data/types'
import { NS } from '../i18n'
import { groupKind, topicOf } from '../model/text'
import { openYaml } from '../tabs'
import { ReloadButton } from './ReloadButton'
import { apiVersionOf, useKinds } from './useKinds'
import { useNamespace } from './useNamespace'
import '@/shared/tabPage.css'
import '../gateway.css'

/** BackendTLSPolicies: the backends they target, how their certificates are checked and by which Gateways. */
export function BackendTLSPoliciesPage() {
  const { t } = useTranslation(NS)
  const ns = useNamespace()
  const kinds = useKinds()
  const query = usePluginQuery(() => gatewayData().listBackendTLSPolicies(ns), [ns], { topics: [topicOf('backendtlspolicies')], namespace: ns })
  const columns = useMemo<Column<BackendTLSPolicy>[]>(
    () => [
      { key: 'name', header: t('columns.name'), render: (p) => p.name, sortValue: (p) => p.name },
      { key: 'namespace', header: t('columns.namespace'), render: (p) => p.namespace, sortValue: (p) => p.namespace },
      {
        key: 'targets',
        header: t('columns.targets'),
        render: (p) => (
          <span className="gateway-mono">
            {p.targets.map((x) => `${groupKind(x.group, x.kind)}/${x.name}${x.sectionName ? `:${x.sectionName}` : ''}`).join(', ')}
          </span>
        ),
      },
      { key: 'hostname', header: t('columns.hostname'), render: (p) => <span className="gateway-mono">{p.hostname || '—'}</span> },
      {
        key: 'ca',
        header: t('columns.ca'),
        render: (p) => <span className="gateway-mono">{p.wellKnownCACertificates || p.caCertificateRefs.join(', ') || '—'}</span>,
      },
      { key: 'ancestors', header: t('columns.ancestors'), render: (p) => <ParentList parents={p.ancestors} /> },
      { key: 'accepted', header: t('columns.accepted'), render: (p) => <StatusBadge status={p.accepted} kind="accepted" /> },
      { key: 'age', header: t('columns.age'), render: (p) => p.age },
    ],
    [t],
  )
  return (
    <Page title={t('tlsPolicies.title')} className="gateway-wide" actions={<ReloadButton />}>
      <QueryBody query={query} unavailable={t('tlsPolicies.unavailable')} loading={t('tlsPolicies.loading')} empty={t('tlsPolicies.empty')} emptyIcon="lock">
        {(rows) => (
          <Table columns={columns} rows={rows} rowKey={(p) => `${p.namespace}/${p.name}`}
            onRowClick={(p) => openYaml(apiVersionOf(kinds.data, 'backendtlspolicies'), 'BackendTLSPolicy', p.namespace, p.name)} />
        )}
      </QueryBody>
    </Page>
  )
}
