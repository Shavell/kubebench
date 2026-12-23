import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { formatAge } from './eventModel'
import { Button } from './Button'
import { Icon } from './Icon'
import './StaleDataNotice.css'

/** How often the age of the shown data is updated. */
const TICK_MS = 5_000

interface StaleDataNoticeProps {
  /** `QueryState.stale`: nothing is shown while false. */
  stale: boolean
  /** Why the last refresh failed (`QueryState.error`). */
  error: string | null
  /** When the shown data was read (`QueryState.lastSuccessAt`). */
  lastSuccessAt: number | null
  /** Tries the refresh again, e.g. refreshData. */
  onRetry: () => void
}

/**
 * Above a list whose last refresh failed transiently (useQuery with
 * `keepOnTransientError`): the rows stay, with why they could not be
 * refreshed and how old they are.
 */
export function StaleDataNotice({ stale, error, lastSuccessAt, onRetry }: StaleDataNoticeProps) {
  const { t } = useTranslation()
  const [now, setNow] = useState(() => Date.now())
  useEffect(() => {
    if (!stale) return
    const timer = setInterval(() => setNow(Date.now()), TICK_MS)
    return () => clearInterval(timer)
  }, [stale])
  if (!stale) return null
  const age = lastSuccessAt === null ? null : formatAge(Math.max(0, now - lastSuccessAt) / 60_000)
  return (
    <div className="kb-stale-data" role="status">
      <Icon name="warning" size={14} />
      <span className="kb-stale-data__text">
        {age === null
          ? t('lists.staleUnknownAge', { reason: error ?? '' })
          : t('lists.stale', { reason: error ?? '', age })}
      </span>
      <Button variant="secondary" icon="refresh" onClick={onRetry}>
        {t('common.retry')}
      </Button>
    </div>
  )
}
