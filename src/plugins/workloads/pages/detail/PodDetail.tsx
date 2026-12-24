import { useState } from 'react'
import { actionChecks, useAccessPermission } from '@/core/clusterAccess'
import { ResourceActionButtons } from '@/core/plugin/ResourceActionButtons'
import { useLayoutStore } from '@/core/store/layoutStore'
import { useMetricsSource, useSettingsStore } from '@/core/store/settingsStore'
import { useProviderQuery } from '@/data/DataContext'
import type { Pod } from '@/data/types'
import { Badge } from '@/shared/Badge'
import { Button } from '@/shared/Button'
import { EventsTable } from '@/shared/EventsTable'
import { Icon } from '@/shared/Icon'
import { Toolbar } from '@/shared/Toolbar'
import { MetricChart } from '@/shared/charts/MetricChart'
import { chartColor } from '@/shared/charts/chartTheme'
import { DeletePodDialog } from '../../DeletePodDialog'
import { ResourceEditButtons } from '../../editing/ResourceEditButtons'
import { useWorkloadsTranslation, WORKLOADS_NS } from '../../i18n'
import { PodOpsActions } from '../../ops/PodOpsActions'
import { WorkloadOpsDialogs } from '../../ops/WorkloadOpsDialogs'
import { DetailRow, DetailSection } from './DetailBits'
import '@/shared/tabPage.css'

export function PodDetail({ pod, tabId }: { pod: Pod; tabId: string }) {
  const { t } = useWorkloadsTranslation()
  // With impersonation the cluster's RBAC decides too (design §7.20).
  const ref = { kind: 'Pod', namespace: pod.namespace, name: pod.name }
  const exec = useAccessPermission('exec', actionChecks.shell(ref))
  const write = useAccessPermission('write', actionChecks.delete(ref))
  const openTab = useLayoutStore((s) => s.openTab)
  const closeTab = useLayoutStore((s) => s.closeTab)
  const [deleting, setDeleting] = useState(false)
  const windowMinutes = useSettingsStore((s) => s.metricsWindow)
  const source = useMetricsSource()
  const container = pod.containers[0]

  const cpu = useProviderQuery(
    (p) => p.metrics.podSeries(pod.namespace, pod.name, 'cpu', windowMinutes),
    [pod.namespace, pod.name, windowMinutes, source],
  )
  const memory = useProviderQuery(
    (p) => p.metrics.podSeries(pod.namespace, pod.name, 'memory', windowMinutes),
    [pod.namespace, pod.name, windowMinutes, source],
  )

  const openLogs = () =>
    openTab({
      id: `logs:${pod.namespace}/${pod.name}`,
      title: t('detail.logsTabTitle', { name: pod.name }),
      titleKey: 'detail.logsTabTitle',
      titleNs: WORKLOADS_NS,
      titleValues: { name: pod.name },
      icon: 'output',
      kind: 'pod-logs',
      props: { namespace: pod.namespace, pod: pod.name, container: container.name },
    })

  const openShell = () =>
    openTab({
      id: `exec:${pod.namespace}/${pod.name}`,
      title: `${pod.name} · sh`,
      icon: 'terminal',
      kind: 'pod-exec',
      props: {
        namespace: pod.namespace,
        pod: pod.name,
        container: container.name,
        env: container.env,
      },
    })

  const resource = { kind: 'Pod', apiVersion: 'v1', namespace: pod.namespace, name: pod.name }

  return (
    <div className="page">
      <Toolbar title={`${pod.namespace} / ${pod.name}`}>
        <button className="kb-button kb-button--secondary" onClick={openLogs}>
          <Icon name="output" size={14} /> {t('common.logs')}
        </button>
        <button
          className="kb-button kb-button--secondary"
          onClick={openShell}
          disabled={!exec.allowed}
          title={exec.reason ?? undefined}
        >
          <Icon name="terminal" size={14} /> {t('actions.shell')}
        </button>
        <ResourceEditButtons resource={resource} withDelete={false} />
        <Button
          variant="danger"
          icon="trash"
          onClick={() => setDeleting(true)}
          disabled={!write.allowed}
          title={write.reason ?? undefined}
        >
          {t('common.delete')}
        </Button>
        <PodOpsActions pod={pod} onDeleted={() => closeTab(tabId)} />
        <ResourceActionButtons resource={resource} />
      </Toolbar>
      <DeletePodDialog
        pod={deleting ? pod : null}
        onClose={() => setDeleting(false)}
        onDeleted={() => closeTab(tabId)}
      />
      <WorkloadOpsDialogs />
      <div className="detail">
        <div className="detail__grid">
          <DetailRow label={t('columns.status')} value={<Badge>{pod.status}</Badge>} />
          <DetailRow label={t('columns.ready')} value={`${pod.readyContainers}/${pod.totalContainers}`} />
          <DetailRow label={t('columns.restarts')} value={String(pod.restarts)} />
          <DetailRow label={t('detail.fields.controlledBy')} value={pod.controlledBy ?? '—'} />
          <DetailRow label={t('columns.node')} value={pod.node || '—'} />
          <DetailRow label={t('detail.fields.podIP')} value={pod.podIP || '—'} />
          <DetailRow label={t('columns.age')} value={pod.age} />
        </div>

        <DetailSection title={t('detail.utilization', { minutes: windowMinutes })} />
        <div className="detail__charts">
          <MetricChart title={t('columns.cpu')} series={cpu} color={chartColor('blue')} height={150} />
          <MetricChart title={t('columns.memory')} series={memory} color={chartColor('purple')} height={150} />
        </div>

        <DetailSection title={t('common.labels')} />
        {Object.entries(pod.labels).map(([k, v]) => (
          <span key={k} className="detail__chip">
            {k}={v}
          </span>
        ))}

        {pod.containers.map((c) => (
          <div key={c.name}>
            <DetailSection title={t('detail.container', { name: c.name })} />
            <div className="detail__grid">
              <DetailRow label={t('detail.fields.image')} value={c.image} />
              <DetailRow
                label={t('detail.fields.command')}
                value={c.command ? <code className="detail__code">{c.command.join(' ')}</code> : '—'}
              />
              <DetailRow
                label={t('detail.fields.args')}
                value={c.args ? <code className="detail__code">{c.args.join(' ')}</code> : '—'}
              />
              <DetailRow label={t('columns.ports')} value={c.ports ?? '—'} />
              <DetailRow
                label={t('detail.fields.requests')}
                value={t('detail.resourceAmounts', { cpu: c.requests.cpu, memory: c.requests.memory })}
              />
              <DetailRow
                label={t('detail.fields.limits')}
                value={t('detail.resourceAmounts', { cpu: c.limits.cpu, memory: c.limits.memory })}
              />
            </div>
            <div className="detail__subheading">{t('detail.environment')}</div>
            <table className="kb-table detail__env">
              <thead>
                <tr>
                  <th>{t('common.name')}</th>
                  <th>{t('common.value')}</th>
                </tr>
              </thead>
              <tbody>
                {c.env.map((e) => (
                  <tr key={e.name}>
                    <td>
                      <code className="detail__code">{e.name}</code>
                    </td>
                    <td>{e.value}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        ))}

        <DetailSection title={t('common.events')} />
        <EventsTable kind="Pod" namespace={pod.namespace} name={pod.name} uid={pod.uid} />
      </div>
    </div>
  )
}
