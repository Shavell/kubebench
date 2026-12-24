import { ResourceActionButtons } from '@/core/plugin/ResourceActionButtons'
import { useLayoutStore } from '@/core/store/layoutStore'
import { useProviderQuery, type QueryState } from '@/data/DataContext'
import type { TabDescriptor } from '@/core/plugin/types'
import { Badge } from '@/shared/Badge'
import { EmptyState } from '@/shared/EmptyState'
import { EventsTable } from '@/shared/EventsTable'
import { Toolbar } from '@/shared/Toolbar'
import { Unavailable } from '@/shared/Unavailable'
import { ResourceDialogs } from '../editing/ResourceDialogs'
import { ResourceEditButtons } from '../editing/ResourceEditButtons'
import { useWorkloadsTranslation } from '../i18n'
import { DetailRow, DetailSection } from './detail/DetailBits'
import { PodDetail } from './detail/PodDetail'
import { NodeDetail } from './detail/NodeDetail'
import { DeploymentDetail } from './detail/DeploymentDetail'
import { detailState } from './detailState'
import '@/shared/tabPage.css'

/** A kind's detail page, with the dialogs its toolbar and menus open. */
export function ResourceDetailPage({ tab }: { tab: TabDescriptor }) {
  return (
    <>
      <ResourceDetail tab={tab} />
      <ResourceDialogs />
    </>
  )
}

function ResourceDetail({ tab }: { tab: TabDescriptor }) {
  const { t } = useWorkloadsTranslation()
  const kind = tab.props?.kind as string
  const namespace = (tab.props?.namespace as string | null) ?? null
  const name = tab.props?.name as string
  const closeTab = useLayoutStore((s) => s.closeTab)
  const closeThisTab = () => closeTab(tab.id)

  // Only the object itself is read (a list of its kind narrowed to its
  // name, in its namespace), and re-read on live updates of that kind;
  // the other queries resolve to null at once.
  const ns = namespace ?? undefined
  const scope = (of: string, topic: string) => (kind === of ? { topics: [topic], namespace: ns } : undefined)
  const pods = useProviderQuery(
    (p) => (kind === 'Pod' ? p.cluster.listPods(ns, { name }) : Promise.resolve(null)),
    [kind, ns, name],
    scope('Pod', 'pods'),
  )
  const nodes = useProviderQuery(
    (p) => (kind === 'Node' ? p.cluster.listNodes({ name }) : Promise.resolve(null)),
    [kind, name],
    scope('Node', 'nodes'),
  )
  const deployments = useProviderQuery(
    (p) => (kind === 'Deployment' ? p.cluster.listDeployments(ns, { name }) : Promise.resolve(null)),
    [kind, ns, name],
    scope('Deployment', 'deployments'),
  )
  const services = useProviderQuery(
    (p) => (kind === 'Service' ? p.cluster.listServices(ns, { name }) : Promise.resolve(null)),
    [kind, ns, name],
    scope('Service', 'services'),
  )

  /** Shown until the object turns up: why its list failed, a loading line, or that it no longer exists. */
  const pending = (query: QueryState<unknown>, found: boolean) => {
    const state = detailState(query, found)
    if (state === 'gone') return <EmptyState icon="trash" title={t('detail.gone', { kind, name })} hint={t('detail.goneHint')} />
    return state === 'failed' ? (
      <Unavailable code={query.errorCode} reasonCode={query.errorReason} reason={query.error} title={t('detail.loadFailed', { name })} />
    ) : (
      <div className="page-loading">{t('detail.loading', { name })}</div>
    )
  }

  if (kind === 'Pod') {
    const pod = pods.data?.find((p) => p.namespace === namespace && p.name === name)
    if (!pod) return pending(pods, false)
    return <PodDetail pod={pod} tabId={tab.id} />
  }

  if (kind === 'Node') {
    const node = nodes.data?.find((n) => n.name === name)
    if (!node) return pending(nodes, false)
    return <NodeDetail node={node} onDeleted={closeThisTab} />
  }

  if (kind === 'Deployment') {
    const d = deployments.data?.find((x) => x.namespace === namespace && x.name === name)
    if (!d) return pending(deployments, false)
    return <DeploymentDetail deployment={d} onDeleted={closeThisTab} />
  }

  if (kind === 'Service') {
    const s = services.data?.find((x) => x.namespace === namespace && x.name === name)
    if (!s) return pending(services, false)
    const resource = { kind: 'Service', apiVersion: 'v1', namespace: s.namespace, name: s.name }
    return (
      <div className="page">
        <Toolbar title={`${s.namespace} / ${s.name}`}>
          <ResourceEditButtons resource={resource} onDeleted={closeThisTab} />
          <ResourceActionButtons resource={resource} />
        </Toolbar>
        <div className="detail">
          <div className="detail__grid">
            <DetailRow label={t('columns.type')} value={s.type} />
            <DetailRow label={t('columns.clusterIP')} value={s.clusterIP} />
            <DetailRow label={t('columns.externalIP')} value={s.externalIP ?? '—'} />
            <DetailRow label={t('columns.ports')} value={s.ports} />
            <DetailRow label={t('columns.age')} value={s.age} />
            <DetailRow label={t('columns.status')} value={<Badge tone="success">{t('detail.serviceActive')}</Badge>} />
          </div>
          <DetailSection title={t('common.events')} />
          <EventsTable kind="Service" namespace={s.namespace} name={s.name} uid={s.uid} />
        </div>
      </div>
    )
  }

  return <div className="page-loading">{t('detail.unknownKind', { kind })}</div>
}
