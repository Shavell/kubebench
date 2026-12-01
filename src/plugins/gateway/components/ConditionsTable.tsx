import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'
import { Badge } from '@/shared/Badge'
import { Table, type Column } from '@/shared/Table'
import type { ConditionStatus, GatewayCondition } from '../data/types'
import { NS } from '../i18n'
import { statusTone } from '../model/text'

/** Status conditions as reported by the controller. */
export function ConditionsTable({ conditions }: { conditions: GatewayCondition[] }) {
  const { t } = useTranslation(NS)
  const columns = useMemo<Column<GatewayCondition>[]>(
    () => [
      { key: 'type', header: t('conditions.type'), render: (c) => c.type },
      { key: 'status', header: t('conditions.status'), render: (c) => <Badge tone={statusTone(c.status as ConditionStatus)}>{c.status}</Badge> },
      { key: 'reason', header: t('conditions.reason'), render: (c) => c.reason || '—' },
      { key: 'message', header: t('conditions.message'), render: (c) => <span className="gateway-message">{c.message || '—'}</span> },
    ],
    [t],
  )
  if (conditions.length === 0) return <p className="gateway-muted">{t('conditions.none')}</p>
  return <Table columns={columns} rows={conditions} rowKey={(c) => c.type} />
}
