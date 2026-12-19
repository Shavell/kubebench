import { actionChecks, useAccessPermission } from '@/core/clusterAccess'
import { useProviders } from '@/data/DataContext'
import type { K8sNode } from '@/data/types'
import { Button } from '@/shared/Button'
import { useWorkloadsTranslation } from '../i18n'
import * as act from './actions'
import { useBusy } from './useBusy'

/** Node detail toolbar: cordon or uncordon, drain, taints. */
export function NodeOpsActions({ node }: { node: K8sNode }) {
  const { t } = useWorkloadsTranslation()
  const ref = { kind: 'Node', name: node.name }
  const write = useAccessPermission('write', actionChecks.cordon(ref))
  const drain = useAccessPermission('write', actionChecks.drain(ref))
  const taints = useAccessPermission('write', actionChecks.taints(ref))
  const { workloadOps } = useProviders()
  const [busy, run] = useBusy()
  const denied = write.reason ?? undefined

  return (
    <>
      <Button
        variant="secondary"
        icon={node.unschedulable ? 'pass' : 'circle-slash'}
        busy={busy}
        disabled={!write.allowed}
        title={denied}
        onClick={() => run(() => act.toggleCordon(workloadOps, node))}
      >
        {t(node.unschedulable ? 'workloadOps.node.uncordon' : 'workloadOps.node.cordon')}
      </Button>
      <Button variant="secondary" icon="debug-step-out" disabled={!drain.allowed} title={drain.reason ?? undefined} onClick={() => act.drainNode(node)}>
        {t('workloadOps.node.drain')}
      </Button>
      <Button variant="secondary" icon="tag" disabled={!taints.allowed} title={taints.reason ?? undefined} onClick={() => act.editTaints(node)}>
        {t('workloadOps.node.editTaints')}
      </Button>
    </>
  )
}
