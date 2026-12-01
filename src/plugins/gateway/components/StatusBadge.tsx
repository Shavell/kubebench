import { useTranslation } from 'react-i18next'
import { Badge } from '@/shared/Badge'
import type { ConditionStatus } from '../data/types'
import { NS } from '../i18n'
import { statusTone } from '../model/text'

/**
 * A condition status as a badge: `kind` picks the wording ("Accepted" /
 * "Rejected", "Programmed" / "Not programmed", …); a status no
 * controller reported yet reads "Pending".
 */
export function StatusBadge({ status, kind, title }: { status: ConditionStatus; kind: 'accepted' | 'programmed' | 'resolved'; title?: string }) {
  const { t } = useTranslation(NS)
  const badge = <Badge tone={statusTone(status)}>{t(`status.${kind}.${status || 'none'}`)}</Badge>
  return title ? <span title={title}>{badge}</span> : badge
}
