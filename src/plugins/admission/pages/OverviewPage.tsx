import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import type { TabDescriptor } from '@/core/plugin/types'
import { reasonText } from '@/core/reasons'
import { refreshData } from '@/data/DataContext'
import { formatNumber } from '@/i18n/format'
import { Badge } from '@/shared/Badge'
import { Button } from '@/shared/Button'
import { EmptyState } from '@/shared/EmptyState'
import { ListFilterBar } from '@/shared/ListFilterBar'
import { Page, PageSection } from '@/shared/Page'
import { Table, type Column } from '@/shared/Table'
import { Unavailable } from '@/shared/Unavailable'
import { ActionBadges } from '../components/Badges'
import { PolicyTable } from '../components/PolicyTable'
import type { AdmissionBinding, AdmissionEngine, AdmissionWebhook, EngineId, ReportSummary } from '../data/types'
import { NS } from '../i18n'
import { openOverview, openPolicy, openWebhook, openWebhookList } from '../tabs'
import { useOverview } from './useOverview'
import '@/shared/tabPage.css'
import '../admission.css'

/** The engine cards: served or not, at which version, and why a list failed. */
function Engines({ engines }: { engines: AdmissionEngine[] }) {
  const { t } = useTranslation(NS)
  return (
    <div className="admission-engines">
      {engines.map((e) => (
        <button
          type="button"
          key={e.id}
          className="admission-engine kb-button kb-button--secondary"
          disabled={!e.served}
          onClick={() => openOverview(e.id)}
          title={e.served ? t('overview.openEngine') : undefined}
        >
          <span className="admission-engine__name">{t(`engines.${e.id}`)}</span>
          {e.served ? (
            <span className="admission-mono">{e.apiVersion}</span>
          ) : (
            <span className="admission-muted">{t('overview.notServed')}</span>
          )}
          {e.error && <span className="admission-engine__error">{reasonText(e.errorReason, e.errorParams, e.error)}</span>}
        </button>
      ))}
    </div>
  )
}

/**
 * The admission view (design §7.19): webhook configurations next to every
 * policy engine's policies, with status, actions and violations. With the
 * tab prop `engine`, one engine's policies (and its bindings or reports).
 */
export function OverviewPage({ tab }: { tab: TabDescriptor }) {
  const { t } = useTranslation(NS)
  const engine = tab.props?.engine as EngineId | undefined
  const [search, setSearch] = useState('')
  const query = useOverview()
  const o = query.data

  const needle = search.trim().toLowerCase()
  const policies = useMemo(
    () =>
      (o?.policies ?? []).filter(
        (p) => (!engine || p.engine === engine) && (!needle || `${p.kind} ${p.namespace}/${p.name} ${p.targets.join(' ')}`.toLowerCase().includes(needle)),
      ),
    [o, engine, needle],
  )
  const bindings = (o?.bindings ?? []).filter((b) => !engine || b.engine === engine)

  const bindingColumns = useMemo<Column<AdmissionBinding>[]>(
    () => [
      { key: 'name', header: t('columns.name'), render: (b) => b.name, sortValue: (b) => b.name },
      { key: 'policy', header: t('columns.policy'), render: (b) => b.policy },
      { key: 'actions', header: t('columns.actions'), render: (b) => <ActionBadges actions={b.actions} /> },
      { key: 'param', header: t('columns.paramRef'), render: (b) => <span className="admission-mono">{b.paramRef || '—'}</span> },
      { key: 'scope', header: t('columns.scope'), render: (b) => t(b.scoped ? 'values.scoped' : 'values.everything') },
      { key: 'age', header: t('columns.age'), render: (b) => b.age },
    ],
    [t],
  )
  const webhookColumns = useMemo<Column<AdmissionWebhook>[]>(
    () => [
      { key: 'kind', header: t('columns.kind'), render: (w) => w.kind, sortValue: (w) => w.kind },
      { key: 'name', header: t('columns.name'), render: (w) => w.name, sortValue: (w) => w.name },
      { key: 'webhooks', header: t('columns.webhooks'), render: (w) => String(w.webhooks), sortValue: (w) => w.webhooks },
      {
        key: 'failure',
        header: t('columns.failurePolicy'),
        render: (w) => (
          <span className="admission-badges">
            {w.failurePolicies.map((f) => <Badge key={f} tone={f === 'Fail' ? 'warning' : 'neutral'}>{f}</Badge>)}
          </span>
        ),
      },
      { key: 'targets', header: t('columns.service'), render: (w) => <span className="admission-mono">{w.targets.join(', ') || '—'}</span> },
      { key: 'age', header: t('columns.age'), render: (w) => w.age },
    ],
    [t],
  )
  const reportColumns = useMemo<Column<ReportSummary>[]>(
    () => [
      { key: 'namespace', header: t('columns.namespace'), render: (r) => r.namespace || t('values.clusterScope'), sortValue: (r) => r.namespace },
      { key: 'reports', header: t('columns.reports'), render: (r) => formatNumber(r.reports) },
      { key: 'pass', header: t('results.pass'), render: (r) => formatNumber(r.pass), sortValue: (r) => r.pass },
      {
        key: 'fail',
        header: t('results.fail'),
        render: (r) => <span className={r.fail > 0 ? 'admission-violations' : undefined}>{formatNumber(r.fail)}</span>,
        sortValue: (r) => r.fail,
      },
      { key: 'warn', header: t('results.warn'), render: (r) => formatNumber(r.warn), sortValue: (r) => r.warn },
      { key: 'error', header: t('results.error'), render: (r) => formatNumber(r.error), sortValue: (r) => r.error },
      { key: 'skip', header: t('results.skip'), render: (r) => formatNumber(r.skip) },
    ],
    [t],
  )

  const body = () => {
    if (query.error) {
      return <Unavailable code={query.errorCode} reasonCode={query.errorReason} reason={query.error} title={t('overview.unavailable')} onRetry={refreshData} />
    }
    if (!o) return <div className="page-loading">{t('overview.loading')}</div>
    const showReports = (!engine || engine === 'kyverno') && o.reports.length > 0
    return (
      <>
        {!engine && <Engines engines={o.engines} />}
        <PageSection title={t('overview.policies', { count: policies.length })}>
          {policies.length === 0 ? (
            <EmptyState icon={needle ? 'search' : 'law'} title={needle ? t('overview.noMatch') : t('overview.noPolicies')} />
          ) : (
            <PolicyTable policies={policies} showEngine={!engine} />
          )}
        </PageSection>
        {bindings.length > 0 && (
          <PageSection title={t('overview.bindings', { count: bindings.length })}>
            <Table
              columns={bindingColumns}
              rows={bindings}
              rowKey={(b) => `${b.resource}/${b.name}`}
              onRowClick={(b) => {
                const p = o.policies.find((x) => x.engine === b.engine && x.name === b.policy)
                if (p) openPolicy({ group: p.group, resource: p.resource, namespace: '', name: p.name })
              }}
            />
          </PageSection>
        )}
        {showReports && (
          <PageSection title={t('overview.reports')}>
            <Table columns={reportColumns} rows={o.reports} rowKey={(r) => r.namespace || '-'} />
          </PageSection>
        )}
        {!engine && (
          <PageSection title={o.webhooksError ? t('overview.webhooksPartial') : t('overview.webhooks', { count: o.webhooks.length })}>
            <div className="admission-badges admission-webhook-lists">
              <Button variant="secondary" icon="list-flat" onClick={() => openWebhookList('validatingwebhookconfigurations')}>
                {t('webhooks.lists.validatingwebhookconfigurations')}
              </Button>
              <Button variant="secondary" icon="list-flat" onClick={() => openWebhookList('mutatingwebhookconfigurations')}>
                {t('webhooks.lists.mutatingwebhookconfigurations')}
              </Button>
            </div>
            {o.webhooksError && (
              <Unavailable
                compact
                reasonCode={o.webhooksErrorReason}
                reason={reasonText(o.webhooksErrorReason, o.webhooksErrorParams, o.webhooksError)}
                title={t('overview.webhooksUnavailable')}
              />
            )}
            {o.webhooks.length === 0 ? (
              !o.webhooksError && <p className="admission-muted">{t('overview.noWebhooks')}</p>
            ) : (
              <Table columns={webhookColumns} rows={o.webhooks} rowKey={(w) => `${w.resource}/${w.name}`} onRowClick={(w) => openWebhook(w.resource, w.name)} />
            )}
          </PageSection>
        )}
      </>
    )
  }

  const total = (o?.policies ?? []).filter((p) => !engine || p.engine === engine).length
  return (
    <Page
      title={engine ? t(`engines.${engine}`) : t('overview.title')}
      className="admission-wide"
      actions={
        <>
          <ListFilterBar search={search} onSearch={setSearch} summary={o ? t('summary', { shown: policies.length, total }) : undefined} />
          <Button variant="secondary" icon="refresh" onClick={refreshData}>
            {t('actions.reload')}
          </Button>
        </>
      }
    >
      {body()}
    </Page>
  )
}
