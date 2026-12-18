import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'
import type { TabDescriptor } from '@/core/plugin/types'
import { refreshData } from '@/data/DataContext'
import { usePluginQuery } from '@/data/pluginData'
import { formatNumber } from '@/i18n/format'
import { Button } from '@/shared/Button'
import { Page, PageSection } from '@/shared/Page'
import { Table, type Column } from '@/shared/Table'
import { Unavailable } from '@/shared/Unavailable'
import { ActionBadges, StateBadge } from '../components/Badges'
import { PolicyTable } from '../components/PolicyTable'
import { admissionData } from '../data'
import type { AdmissionBinding, PolicyRule, PolicyViolation } from '../data/types'
import { NS } from '../i18n'
import { openYaml, type PolicyTabProps } from '../tabs'
import { bindingDisplay } from './bindingDisplay'
import '@/shared/tabPage.css'
import '../admission.css'

/** Kyverno's report resources, whose changes change a Kyverno policy's violations. */
const REPORT_TOPICS = ['policyreports.wgpolicyk8s.io', 'clusterpolicyreports.wgpolicyk8s.io']

/** One policy: summary, rules, and by engine its bindings, constraints or violations. */
export function PolicyDetailPage({ tab }: { tab: TabDescriptor }) {
  const { t } = useTranslation(NS)
  const { group, resource, namespace, name } = tab.props as unknown as PolicyTabProps
  const topics = [`${resource}.${group}`, ...(group === 'kyverno.io' ? REPORT_TOPICS : [])]
  if (group === 'admissionregistration.k8s.io') topics.push(`${resource.replace(/policies$/, 'policybindings')}.${group}`)
  const query = usePluginQuery(() => admissionData().getPolicy(group, resource, name, namespace || undefined), [group, resource, namespace, name], {
    topics,
  })
  const p = query.data
  const qualified = namespace ? `${namespace}/${name}` : name

  const ruleColumns = useMemo<Column<PolicyRule>[]>(
    () => [
      { key: 'name', header: t('columns.name'), render: (r) => r.name },
      { key: 'type', header: t('columns.type'), render: (r) => r.type || '—' },
      { key: 'detail', header: t('columns.detail'), render: (r) => <pre className="admission-code">{r.detail || '—'}</pre> },
      { key: 'message', header: t('columns.message'), render: (r) => <span className="admission-message">{r.message || '—'}</span> },
    ],
    [t],
  )
  const bindingColumns = useMemo<Column<AdmissionBinding>[]>(
    () => [
      { key: 'name', header: t('columns.name'), render: (b) => b.name },
      { key: 'actions', header: t('columns.actions'), render: (b) => <ActionBadges actions={b.actions} /> },
      { key: 'param', header: t('columns.paramRef'), render: (b) => <span className="admission-mono">{b.paramRef || '—'}</span> },
      { key: 'scope', header: t('columns.scope'), render: (b) => t(b.scoped ? 'values.scoped' : 'values.everything') },
      { key: 'age', header: t('columns.age'), render: (b) => b.age },
    ],
    [t],
  )
  const violationColumns = useMemo<Column<PolicyViolation>[]>(
    () => [
      { key: 'kind', header: t('columns.kind'), render: (v) => v.kind, sortValue: (v) => v.kind },
      { key: 'name', header: t('columns.name'), render: (v) => v.name, sortValue: (v) => v.name },
      { key: 'namespace', header: t('columns.namespace'), render: (v) => v.namespace || '—', sortValue: (v) => v.namespace },
      { key: 'rule', header: t('columns.rule'), render: (v) => v.rule || '—' },
      { key: 'action', header: t('columns.action'), render: (v) => v.action || '—' },
      { key: 'message', header: t('columns.message'), render: (v) => <span className="admission-message">{v.message}</span> },
    ],
    [t],
  )

  if (!p) {
    if (query.error) {
      return <Unavailable code={query.errorCode} reasonCode={query.errorReason} reason={query.error} title={t('policy.unavailable', { name: qualified })} onRetry={refreshData} />
    }
    return <div className="page-loading">{t('policy.loading', { name: qualified })}</div>
  }

  const bound = p.engine === 'vap' || p.engine === 'map'
  const bindings = bindingDisplay(p.bindings, p.bindingList)
  return (
    <Page
      title={t('policy.title', { kind: p.kind, name: qualified })}
      className="admission-wide"
      actions={
        <>
          <Button variant="secondary" icon="file-code" onClick={() => openYaml(p.apiVersion, p.kind, p.namespace, p.name)}>
            {t('actions.yaml')}
          </Button>
          <Button variant="secondary" icon="refresh" onClick={refreshData}>
            {t('actions.reload')}
          </Button>
        </>
      }
    >
      <div className="detail__grid">
        <span className="detail__label">{t('columns.engine')}</span>
        <span className="detail__value">{t(`engines.${p.engine}`)}</span>
        <span className="detail__label">{t('columns.kind')}</span>
        <span className="detail__value admission-mono">{p.apiVersion} {p.kind}</span>
        <span className="detail__label">{t('columns.status')}</span>
        <span className="detail__value"><StateBadge state={p.status} /></span>
        {p.message && (
          <>
            <span className="detail__label">{t('columns.message')}</span>
            <span className="detail__value admission-message">{p.message}</span>
          </>
        )}
        <span className="detail__label">{t('columns.actions')}</span>
        <span className="detail__value"><ActionBadges actions={p.actions} /></span>
        <span className="detail__label">{t('columns.targets')}</span>
        <span className="detail__value admission-mono">{p.targets.join(', ') || '—'}</span>
        {p.violations !== null && (
          <>
            <span className="detail__label">{t('columns.violations')}</span>
            <span className={`detail__value${p.violations > 0 ? ' admission-violations' : ''}`}>{formatNumber(p.violations)}</span>
          </>
        )}
        <span className="detail__label">{t('columns.age')}</span>
        <span className="detail__value">{p.age}</span>
      </div>
      {p.status === 'Unbound' && <p className="admission-muted">{t('policy.unboundHint')}</p>}
      {p.ruleList.length > 0 && (
        <PageSection title={t('policy.rules', { count: p.ruleList.length })}>
          <Table columns={ruleColumns} rows={p.ruleList} rowKey={(r) => r.name} />
        </PageSection>
      )}
      {bound && (
        <PageSection title={bindings.kind === 'unknown' ? `${t('columns.bindings')} · ${t('states.Unknown')}` : t('overview.bindings', { count: bindings.count })}>
          {bindings.kind === 'unknown' ? (
            <p className="admission-muted">{t('states.Unknown')}</p>
          ) : bindings.kind === 'empty' ? (
            <p className="admission-muted">{t('policy.noBindings')}</p>
          ) : (
            <Table columns={bindingColumns} rows={p.bindingList} rowKey={(b) => b.name}
              onRowClick={(b) => openYaml(b.apiVersion, b.kind, '', b.name)} />
          )}
        </PageSection>
      )}
      {p.resource === 'constrainttemplates' && (
        <PageSection title={t('policy.constraints', { count: p.constraintList.length })}>
          {p.constraintList.length === 0 ? <p className="admission-muted">{t('policy.noConstraints')}</p> : <PolicyTable policies={p.constraintList} showEngine={false} />}
        </PageSection>
      )}
      {!bound && p.resource !== 'constrainttemplates' && (
        <PageSection title={t('policy.violations', { count: p.violationList.length })}>
          {p.truncated && <p className="admission-muted">{t('policy.truncated', { count: p.violationList.length })}</p>}
          {p.violationList.length === 0 ? (
            <p className="admission-muted">{t('policy.noViolations')}</p>
          ) : (
            <Table columns={violationColumns} rows={p.violationList} rowKey={(v) => `${v.kind}/${v.namespace}/${v.name}/${v.rule ?? ''}/${v.message}`} />
          )}
        </PageSection>
      )}
    </Page>
  )
}
