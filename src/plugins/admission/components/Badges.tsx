import { useTranslation } from 'react-i18next'
import { Badge } from '@/shared/Badge'
import type { PolicyState } from '../data/types'
import { NS } from '../i18n'
import { actionTone, stateTone } from '../model/topics'

/** A policy's state; the message (why it is not ready) as tooltip. */
export function StateBadge({ state, message }: { state: PolicyState; message?: string }) {
  const { t } = useTranslation(NS)
  const badge = <Badge tone={stateTone(state)}>{t(`states.${state}`)}</Badge>
  return message ? <span title={message}>{badge}</span> : badge
}

/** What a violation does, one badge per action (values as the engines spell them). */
export function ActionBadges({ actions }: { actions: string[] }) {
  if (actions.length === 0) return <>—</>
  return (
    <span className="admission-badges">
      {actions.map((a) => <Badge key={a} tone={actionTone(a)}>{a}</Badge>)}
    </span>
  )
}
