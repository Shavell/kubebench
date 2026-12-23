import { useTranslation } from 'react-i18next'
import type { MappingsDrift } from '@/data/types'
import { formatDateTime } from '@/i18n/format'
import { Icon } from '@/shared/Icon'
import { roleKey, sourceKey } from './labels'
import { AUTH_NS } from './namespace'

/**
 * Says that KUBEBENCH_AUTH_GROUP_MAPPINGS changed after the mappings were
 * seeded from it (design §3.6): the change is ignored, so a mapping removed
 * from the configuration may still grant access here.
 */
export function MappingsDriftNotice({ drift }: { drift: MappingsDrift }) {
  const { t } = useTranslation(AUTH_NS)
  const date = formatDateTime(drift.seededAt, { dateStyle: 'medium' })
  const list = drift.missing
    .map((m) => {
      const grant = m.role === 'admin' ? t('mappings.globalAdmin') : t('mappings.onCluster', { role: t(roleKey(m.role)), cluster: m.cluster })
      return `${m.group} (${grant}, ${t(sourceKey(m.source))})`
    })
    .join('; ')
  return (
    <div className="auth__notice auth__notice--warning" role="alert">
      <Icon name="warning" size={13} />
      <div>
        <div>{t(drift.changed ? 'mappings.drift.changed' : 'mappings.drift.missingOnly', { date })}</div>
        <div>{t('mappings.drift.counts', { configured: drift.configured, stored: drift.stored })}</div>
        {list && <div>{t('mappings.drift.missing', { list })}</div>}
      </div>
    </div>
  )
}
