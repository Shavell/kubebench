import { useTranslation } from 'react-i18next'
import type { RouteParent } from '../data/types'
import { NS } from '../i18n'
import { GATEWAY_GROUP, parentText } from '../model/text'
import { openGateway } from '../tabs'
import { StatusBadge } from './StatusBadge'

/** A route's parents, each with its acceptance; Gateways open their detail page. */
export function ParentList({ parents }: { parents: RouteParent[] }) {
  const { t } = useTranslation(NS)
  if (parents.length === 0) return <span className="gateway-muted">{t('routes.noParents')}</span>
  return (
    <ul className="gateway-list">
      {parents.map((p) => {
        const gateway = p.group === GATEWAY_GROUP && p.kind === 'Gateway'
        const why = [p.reason, p.message].filter(Boolean).join(': ') || undefined
        return (
          <li key={parentText(p)}>
            {gateway ? (
              <button
                type="button"
                className="gateway-link gateway-mono"
                onClick={(e) => {
                  e.stopPropagation()
                  openGateway(p.namespace, p.name)
                }}
              >
                {parentText(p)}
              </button>
            ) : (
              <span className="gateway-mono">{parentText(p)}</span>
            )}{' '}
            <StatusBadge status={p.accepted} kind="accepted" title={why} />
          </li>
        )
      })}
    </ul>
  )
}
