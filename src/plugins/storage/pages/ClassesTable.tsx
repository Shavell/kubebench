import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'
import { formatBytes, formatNumber } from '@/i18n/format'
import { Icon } from '@/shared/Icon'
import { Table, type Column } from '@/shared/Table'
import type { StorageClassSummary } from '../data/types'
import { NS } from '../i18n'
import { openResource } from '../tabs'

/**
 * StorageClasses with the claims and volumes using them. `defaultClass`
 * is the one that applies; other classes marked default are flagged too.
 */
export function ClassesTable({ classes, defaultClass }: { classes: StorageClassSummary[]; defaultClass: string }) {
  const { t } = useTranslation(NS)
  const columns = useMemo<Column<StorageClassSummary>[]>(() => {
    // A count whose list failed is unknown, never 0.
    const known = (value: number | null, format: (n: number) => string) =>
      value === null ? <span className="storage-muted" title={t('overview.unknownHint')}>{t('common.unknown')}</span> : format(value)
    return [
      {
        key: 'name',
        header: t('columns.name'),
        sortValue: (c) => c.name,
        render: (c) => (
          <>
            {c.name}
            {c.isDefault && (
              <span
                className="storage-default-marker"
                title={c.name === defaultClass ? t('classes.defaultHint') : t('classes.extraDefaultHint')}
              >
                <Icon name={c.name === defaultClass ? 'star-full' : 'star-empty'} size={12} />
                {t('classes.default')}
              </span>
            )}
          </>
        ),
      },
      {
        key: 'provisioner',
        header: t('columns.provisioner'),
        sortValue: (c) => c.provisioner,
        render: (c) => <span className="storage-mono">{c.provisioner}</span>,
      },
      { key: 'reclaim', header: t('columns.reclaimPolicy'), render: (c) => c.reclaimPolicy },
      { key: 'binding', header: t('columns.bindingMode'), render: (c) => c.volumeBindingMode },
      {
        key: 'expansion',
        header: t('columns.expansion'),
        render: (c) => (c.allowVolumeExpansion ? t('common.yes') : t('common.no')),
      },
      { key: 'pvcs', header: t('columns.pvcs'), sortValue: (c) => c.pvcs ?? -1, render: (c) => known(c.pvcs, formatNumber) },
      { key: 'pvs', header: t('columns.pvs'), sortValue: (c) => c.pvs ?? -1, render: (c) => known(c.pvs, formatNumber) },
      {
        key: 'requested',
        header: t('columns.requested'),
        sortValue: (c) => c.requestedBytes ?? -1,
        render: (c) => known(c.requestedBytes, formatBytes),
      },
      { key: 'age', header: t('columns.age'), render: (c) => c.age },
    ]
  }, [t, defaultClass])
  return (
    <Table
      columns={columns}
      rows={classes}
      rowKey={(c) => c.name}
      onRowClick={(c) => openResource('StorageClass', undefined, c.name)}
    />
  )
}
