import { useTranslation } from 'react-i18next'
import type { Gateway } from '../data/types'
import { NS } from '../i18n'

/**
 * A Gateway's routes: attached (as its controller reports) and referencing
 * (routes whose parentRefs name it), the latter unknown when the routes
 * could not be listed.
 */
export function RouteCounts({ gateway }: { gateway: Gateway }) {
  const { t } = useTranslation(NS)
  if (gateway.routes === null) {
    return <span title={t('gateways.routesUnknownHint')}>{t('gateways.routesUnknown', { attached: gateway.attachedRoutes })}</span>
  }
  return <span title={t('gateways.routesHint')}>{t('gateways.routes', { attached: gateway.attachedRoutes, total: gateway.routes })}</span>
}
