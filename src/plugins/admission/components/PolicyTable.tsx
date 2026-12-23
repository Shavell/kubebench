import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'
import { formatNumber } from '@/i18n/format'
import { Table, type Column } from '@/shared/Table'
import type { AdmissionPolicy } from '../data/types'
import { NS } from '../i18n'
import { openPolicy } from '../tabs'
import { ActionBadges, StateBadge } from './Badges'

/** Policies of any engine; a row opens the policy's detail page. */
export function PolicyTable({ policies, showEngine }: { policies: AdmissionPolicy[]; showEngine: boolean }) {
  const { t } = useTranslation(NS)
  const columns = useMemo<Column<AdmissionPolicy>[]>(() => {
    const all: (Column<AdmissionPolicy> | false)[] = [
      showEngine && { key: 'engine', header: t('columns.engine'), render: (p) => t(`engines.${p.engine}`), sortValue: (p) => p.engine },
      { key: 'kind', header: t('columns.kind'), render: (p) => p.kind, sortValue: (p) => p.kind },
      { key: 'name', header: t('columns.name'), render: (p) => p.name, sortValue: (p) => p.name },
      { key: 'namespace', header: t('columns.namespace'), render: (p) => p.namespace || '—', sortValue: (p) => p.namespace },
      { key: 'status', header: t('columns.status'), render: (p) => <StateBadge state={p.status} message={p.message} />, sortValue: (p) => p.status },
      { key: 'actions', header: t('columns.actions'), render: (p) => <ActionBadges actions={p.actions} /> },
      { key: 'targets', header: t('columns.targets'), render: (p) => <span className="admission-mono">{p.targets.join(', ') || '—'}</span> },
      { key: 'rules', header: t('columns.rules'), render: (p) => String(p.rules), sortValue: (p) => p.rules },
      {
        key: 'links',
        header: t('columns.bindings'),
        render: (p) => {
          if (p.bindings !== null) return String(p.bindings)
          if (p.constraints !== null) return t('values.constraints', { count: p.constraints })
          // A template whose constraints could not be listed: unknown, not 0.
          if (p.resource === 'constrainttemplates') return <span className="admission-muted">{t('values.constraintsUnknown')}</span>
          return '—'
        },
      },
      {
        key: 'violations',
        header: t('columns.violations'),
        render: (p) =>
          p.violations === null ? '—' : <span className={p.violations > 0 ? 'admission-violations' : undefined}>{formatNumber(p.violations)}</span>,
        sortValue: (p) => p.violations ?? -1,
      },
      { key: 'age', header: t('columns.age'), render: (p) => p.age },
    ]
    return all.filter((c): c is Column<AdmissionPolicy> => c !== false)
  }, [t, showEngine])
  return (
    <Table
      columns={columns}
      rows={policies}
      rowKey={(p) => `${p.group}/${p.resource}/${p.namespace}/${p.name}`}
      onRowClick={(p) => openPolicy({ group: p.group, resource: p.resource, namespace: p.namespace, name: p.name })}
    />
  )
}
