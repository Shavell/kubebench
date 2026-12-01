import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'
import type { TabDescriptor } from '@/core/plugin/types'
import { refreshData } from '@/data/DataContext'
import { usePluginQuery } from '@/data/pluginData'
import { Button } from '@/shared/Button'
import { Page, PageSection } from '@/shared/Page'
import { Table, type Column } from '@/shared/Table'
import { Unavailable } from '@/shared/Unavailable'
import { BackendList } from '../components/BackendList'
import { ConditionsTable } from '../components/ConditionsTable'
import { StatusBadge } from '../components/StatusBadge'
import { gatewayData } from '../data'
import type { GatewayListener, GatewayRoute } from '../data/types'
import { NS } from '../i18n'
import { namesGateway } from '../model/text'
import { openClasses, openRoute, openYaml } from '../tabs'
import { ReloadButton } from './ReloadButton'
import { apiVersionOf, topicsWithRoutes, useKinds } from './useKinds'
import '@/shared/tabPage.css'
import '../gateway.css'

/** One Gateway: summary, listeners, the routes that name it and its conditions. */
export function GatewayDetailPage({ tab }: { tab: TabDescriptor }) {
  const { t } = useTranslation(NS)
  const namespace = tab.props?.namespace as string
  const name = tab.props?.name as string
  const kinds = useKinds()
  const query = usePluginQuery(() => gatewayData().getGateway(namespace, name), [namespace, name], {
    // Backends are checked against the Services, so their changes count too.
    topics: [...topicsWithRoutes(kinds.data, ['gateways']), 'services'],
  })
  const g = query.data

  const listenerColumns = useMemo<Column<GatewayListener>[]>(
    () => [
      { key: 'name', header: t('columns.name'), render: (l) => l.name },
      { key: 'protocol', header: t('columns.protocol'), render: (l) => `${l.protocol}:${l.port}` },
      { key: 'hostname', header: t('columns.hostname'), render: (l) => <span className="gateway-mono">{l.hostname || '*'}</span> },
      {
        key: 'tls',
        header: t('columns.tls'),
        render: (l) => (l.tlsMode ? <span className="gateway-mono">{[l.tlsMode, ...l.certificateRefs].join(' · ')}</span> : '—'),
      },
      {
        key: 'allowed',
        header: t('columns.allowedRoutes'),
        render: (l) => [t(`listeners.from.${l.allowedRoutes}`, { defaultValue: l.allowedRoutes }), ...l.allowedKinds].join(' · '),
      },
      { key: 'attached', header: t('columns.attachedRoutes'), render: (l) => String(l.attachedRoutes) },
      {
        key: 'programmed',
        header: t('columns.programmed'),
        render: (l) => {
          const failing = l.conditions.find((c) => c.status !== 'True')
          return <StatusBadge status={l.programmed} kind="programmed" title={failing ? `${failing.type}: ${failing.reason} ${failing.message}`.trim() : undefined} />
        },
      },
    ],
    [t],
  )

  const routeColumns = useMemo<Column<GatewayRoute>[]>(
    () => [
      { key: 'kind', header: t('columns.kind'), render: (r) => r.kind, sortValue: (r) => r.kind },
      { key: 'name', header: t('columns.name'), render: (r) => r.name, sortValue: (r) => r.name },
      { key: 'namespace', header: t('columns.namespace'), render: (r) => r.namespace, sortValue: (r) => r.namespace },
      { key: 'hostnames', header: t('columns.hostnames'), render: (r) => <span className="gateway-mono">{r.hostnames.join(', ') || '*'}</span> },
      {
        key: 'accepted',
        header: t('columns.acceptedHere'),
        render: (r) => {
          // Acceptance by this Gateway: the first parent entry naming it.
          const p = r.parents.find((x) => namesGateway(x, namespace, name))
          return <StatusBadge status={p?.accepted ?? ''} kind="accepted" title={[p?.reason, p?.message].filter(Boolean).join(': ') || undefined} />
        },
      },
      { key: 'backends', header: t('columns.backends'), render: (r) => <BackendList backends={r.rules.flatMap((rule) => rule.backends)} /> },
    ],
    [t, namespace, name],
  )

  if (!g) {
    if (query.error) {
      return (
        <Unavailable code={query.errorCode} reasonCode={query.errorReason} reason={query.error}
          title={t('gateway.unavailable', { name: `${namespace}/${name}` })} onRetry={refreshData} />
      )
    }
    return <div className="page-loading">{t('gateway.loading', { name: `${namespace}/${name}` })}</div>
  }

  return (
    <Page
      title={t('gateway.title', { name: `${namespace}/${name}` })}
      className="gateway-wide"
      actions={
        <>
          <Button variant="secondary" icon="file-code" onClick={() => openYaml(apiVersionOf(kinds.data, 'gateways'), 'Gateway', namespace, name)}>
            {t('actions.yaml')}
          </Button>
          <ReloadButton />
        </>
      }
    >
      <div className="detail__grid">
        <span className="detail__label">{t('columns.class')}</span>
        <span className="detail__value">
          <button type="button" className="gateway-link" onClick={openClasses}>{g.class}</button>
        </span>
        <span className="detail__label">{t('columns.addresses')}</span>
        <span className="detail__value gateway-mono">{g.addresses.join(', ') || '—'}</span>
        <span className="detail__label">{t('columns.accepted')}</span>
        <span className="detail__value"><StatusBadge status={g.accepted} kind="accepted" /></span>
        <span className="detail__label">{t('columns.programmed')}</span>
        <span className="detail__value"><StatusBadge status={g.programmed} kind="programmed" /></span>
        <span className="detail__label">{t('columns.routes')}</span>
        <span className="detail__value" title={t('gateways.routesHint')}>{t('gateways.routes', { attached: g.attachedRoutes, total: g.routes })}</span>
        <span className="detail__label">{t('columns.age')}</span>
        <span className="detail__value">{g.age}</span>
      </div>
      <PageSection title={t('gateway.listeners', { count: g.listeners.length })}>
        <Table columns={listenerColumns} rows={g.listeners} rowKey={(l) => l.name} />
      </PageSection>
      <PageSection title={t('gateway.routeList', { count: g.routeList.length })}>
        {g.routeList.length === 0 ? (
          <p className="gateway-muted">{t('gateway.noRoutes')}</p>
        ) : (
          <Table columns={routeColumns} rows={g.routeList} rowKey={(r) => `${r.resource}/${r.namespace}/${r.name}`}
            onRowClick={(r) => openRoute(r.resource, r.namespace, r.name)} />
        )}
      </PageSection>
      <PageSection title={t('conditions.title')}>
        <ConditionsTable conditions={g.conditions} />
      </PageSection>
    </Page>
  )
}
