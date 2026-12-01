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
import { StatusBadge } from '../components/StatusBadge'
import { gatewayData } from '../data'
import type { RouteParent } from '../data/types'
import { NS } from '../i18n'
import { GATEWAY_GROUP, matchText, parentText, topicOf } from '../model/text'
import { openGateway, openYaml } from '../tabs'
import { ReloadButton } from './ReloadButton'
import '@/shared/tabPage.css'
import '../gateway.css'

/** One route: hostnames, each parent's verdict, and its rules with matches, filters and backends. */
export function RouteDetailPage({ tab }: { tab: TabDescriptor }) {
  const { t } = useTranslation(NS)
  const resource = tab.props?.resource as string
  const namespace = tab.props?.namespace as string
  const name = tab.props?.name as string
  const query = usePluginQuery(() => gatewayData().getRoute(resource, namespace, name), [resource, namespace, name], {
    topics: [topicOf(resource), 'services'],
    namespace,
  })
  const r = query.data

  const parentColumns = useMemo<Column<RouteParent>[]>(
    () => [
      { key: 'parent', header: t('columns.parent'), render: (p) => <span className="gateway-mono">{parentText(p)}</span> },
      { key: 'controller', header: t('columns.controller'), render: (p) => <span className="gateway-mono">{p.controller || '—'}</span> },
      { key: 'accepted', header: t('columns.accepted'), render: (p) => <StatusBadge status={p.accepted} kind="accepted" /> },
      { key: 'resolved', header: t('columns.resolvedRefs'), render: (p) => <StatusBadge status={p.resolvedRefs} kind="resolved" /> },
      {
        key: 'message',
        header: t('conditions.message'),
        render: (p) => <span className="gateway-message">{[p.reason, p.message].filter(Boolean).join(': ') || '—'}</span>,
      },
    ],
    [t],
  )

  if (!r) {
    if (query.error) {
      return (
        <Unavailable code={query.errorCode} reasonCode={query.errorReason} reason={query.error}
          title={t('route.unavailable', { name: `${namespace}/${name}` })} onRetry={refreshData} />
      )
    }
    return <div className="page-loading">{t('route.loading', { name: `${namespace}/${name}` })}</div>
  }

  return (
    <Page
      title={t('route.title', { kind: r.kind, name: `${namespace}/${name}` })}
      className="gateway-wide"
      actions={
        <>
          <Button variant="secondary" icon="file-code" onClick={() => openYaml(r.apiVersion, r.kind, namespace, name)}>
            {t('actions.yaml')}
          </Button>
          <ReloadButton />
        </>
      }
    >
      <div className="detail__grid">
        <span className="detail__label">{t('columns.kind')}</span>
        <span className="detail__value gateway-mono">{r.apiVersion} {r.kind}</span>
        <span className="detail__label">{t('columns.hostnames')}</span>
        <span className="detail__value gateway-mono">{r.hostnames.join(', ') || '*'}</span>
        <span className="detail__label">{t('columns.accepted')}</span>
        <span className="detail__value"><StatusBadge status={r.accepted} kind="accepted" /></span>
        <span className="detail__label">{t('columns.age')}</span>
        <span className="detail__value">{r.age}</span>
      </div>
      <PageSection title={t('route.parents', { count: r.parents.length })}>
        <Table columns={parentColumns} rows={r.parents} rowKey={parentText}
          onRowClick={(p) => p.group === GATEWAY_GROUP && p.kind === 'Gateway' && openGateway(p.namespace, p.name)} />
      </PageSection>
      <PageSection title={t('route.rules', { count: r.rules.length })}>
        {r.rules.map((rule, i) => (
          <div className="gateway-rule" key={rule.name ?? i}>
            <div className="gateway-rule__title">{rule.name ? t('route.namedRule', { index: i + 1, name: rule.name }) : t('route.rule', { index: i + 1 })}</div>
            <div className="detail__grid">
              <span className="detail__label">{t('route.matches')}</span>
              <span className="detail__value">
                {rule.matches.length === 0 ? (
                  <span className="gateway-muted">{t('route.matchAll')}</span>
                ) : (
                  <ul className="gateway-list">
                    {rule.matches.map((m, j) => <li key={j} className="gateway-mono">{matchText(m) || t('route.matchAll')}</li>)}
                  </ul>
                )}
              </span>
              <span className="detail__label">{t('route.filters')}</span>
              <span className="detail__value gateway-mono">{rule.filters.join(', ') || '—'}</span>
              <span className="detail__label">{t('columns.backends')}</span>
              <span className="detail__value"><BackendList backends={rule.backends} /></span>
            </div>
          </div>
        ))}
      </PageSection>
    </Page>
  )
}
