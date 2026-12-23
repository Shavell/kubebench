import { useTranslation } from 'react-i18next'
import { useLayoutStore } from '@/core/store/layoutStore'
import { SidebarErrors } from '@/shared/SidebarErrors'
import { Tree, type TreeNode } from '@/shared/Tree'
import type { EngineId } from './data/types'
import { NS } from './i18n'
import { WEBHOOK_TOPICS } from './model/topics'
import { useOverview } from './pages/useOverview'
import { ICON, openOverview, openWebhookList, overviewTabId } from './tabs'

const ENGINE_ICONS: Record<EngineId, string> = { vap: 'symbol-boolean', map: 'symbol-operator', kyverno: 'shield', gatekeeper: 'lock' }

/** The overview, one entry per served engine (with its policy count) and the webhook lists. */
export function AdmissionSidebar() {
  const { t } = useTranslation(NS)
  const activeTabId = useLayoutStore((s) => s.activeTabId)
  const query = useOverview()
  const data = query.data
  const engines = (data?.engines ?? []).filter((e) => e.served)
  // A count whose list failed is left out, never shown as 0.
  const complete = !engines.some((e) => e.error)

  // Node ids equal the ids of the tabs they open, so the open tab is highlighted.
  const nodes: TreeNode[] = [
    {
      id: overviewTabId(),
      label: t('sidebar.overview'),
      icon: ICON,
      count: complete ? data?.policies.length : undefined,
      children: engines.map((e) => ({
        id: overviewTabId(e.id),
        label: t(`engines.${e.id}`),
        icon: e.error ? 'warning' : ENGINE_ICONS[e.id],
        count: e.error ? undefined : data?.policies.filter((p) => p.engine === e.id).length,
      })),
    },
    {
      id: 'webhooks',
      label: t('sidebar.webhooks'),
      icon: 'symbol-event',
      children: WEBHOOK_TOPICS.map((key) => ({
        id: `reslist:${key}`,
        label: t(`webhooks.lists.${key}`),
        icon: 'symbol-event',
        count: data?.webhooksError ? undefined : data?.webhooks.filter((w) => w.resource === key).length,
      })),
    },
  ]

  return (
    <>
      <Tree
        key={engines.map((e) => e.id).join('|')}
        nodes={nodes}
        selectedId={activeTabId}
        defaultExpanded={[overviewTabId(), 'webhooks']}
        onSelect={(node) => {
          const engine = engines.find((e) => overviewTabId(e.id) === node.id)
          if (engine) openOverview(engine.id)
          else if (node.id === overviewTabId()) openOverview()
          else if (node.id.startsWith('reslist:')) openWebhookList(node.id.slice('reslist:'.length))
        }}
      />
      <SidebarErrors errors={[query]} />
    </>
  )
}
