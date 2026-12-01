import { useTranslation } from 'react-i18next'
import { PLATFORM_NS } from '@/core/locales'
import { useDataMode } from '@/data/mode'
import { Icon } from '@/shared/Icon'

/**
 * "As <user>" when the active cluster impersonates its users (design
 * §7.17): the cluster's RBAC and audit log see that Kubernetes user.
 */
export function ImpersonationItem() {
  const { t } = useTranslation(PLATFORM_NS)
  const { impersonation, cluster } = useDataMode()
  if (!impersonation || !cluster) return null
  const groups = impersonation.groups.length > 0 ? impersonation.groups.join(', ') : t('statusBar.impersonation.noGroups')
  return (
    <div
      className="status-bar__item"
      title={t('statusBar.impersonation.hint', { cluster: cluster.name, user: impersonation.user, groups })}
    >
      <Icon name="person" size={13} />
      <span>{t('statusBar.impersonation.label', { user: impersonation.user })}</span>
    </div>
  )
}
