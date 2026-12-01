import { useTranslation } from 'react-i18next'
import { usePermission } from '@/core/permissions'
import { Badge } from '@/shared/Badge'
import { Button } from '@/shared/Button'
import type { RouteBackend } from '../data/types'
import { NS } from '../i18n'
import { backendText } from '../model/text'
import { openService, openServiceBrowser } from '../tabs'

/**
 * The backends of a rule. A Service that exists opens its detail page and,
 * with the `browse` permission, the service browser; a missing one is
 * marked.
 */
export function BackendList({ backends }: { backends: RouteBackend[] }) {
  const { t } = useTranslation(NS)
  const browse = usePermission('browse')
  if (backends.length === 0) return <span className="gateway-muted">{t('backends.none')}</span>
  return (
    <ul className="gateway-list">
      {backends.map((b, i) => (
        <li key={`${backendText(b)}#${i}`}>
          {b.service && b.exists !== false ? (
            <button
              type="button"
              className="gateway-link gateway-mono"
              title={t('backends.openService')}
              onClick={(e) => {
                e.stopPropagation()
                openService(b.namespace, b.name)
              }}
            >
              {backendText(b)}
            </button>
          ) : (
            <span className="gateway-mono">{backendText(b)}</span>
          )}
          {b.weight !== undefined && <span className="gateway-muted"> {t('backends.weight', { weight: b.weight })}</span>}
          {b.service && b.exists === false && (
            <>
              {' '}
              <Badge tone="error">{t('backends.missing')}</Badge>
            </>
          )}
          {b.service && b.exists !== false && (
            <Button
              variant="secondary"
              icon="globe"
              className="gateway-inline-button"
              disabled={!browse.allowed}
              title={browse.reason ?? t('backends.openBrowser')}
              aria-label={t('backends.openBrowser')}
              onClick={(e) => {
                e.stopPropagation()
                openServiceBrowser(b.namespace, b.name)
              }}
            />
          )}
        </li>
      ))}
    </ul>
  )
}
