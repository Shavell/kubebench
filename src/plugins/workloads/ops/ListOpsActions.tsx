import { actionChecks, useAccessPermission } from '@/core/clusterAccess'
import { MAX_BULK_DELETE, type Pod } from '@/data/types'
import { Button } from '@/shared/Button'
import { useWorkloadsTranslation } from '../i18n'
import * as act from './actions'
import { openOpsDialog } from './opsDialogs'
import { podKey, type PodSelection } from './usePodSelection'

/**
 * Deletes the selected Pods that the list shows (filtered-out ones are never
 * touched), at most MAX_BULK_DELETE at once, as the API takes them.
 */
function DeleteSelectedPods({ pods, selection, stale }: { pods: Pod[]; selection: PodSelection; stale: boolean }) {
  const { t } = useWorkloadsTranslation()
  const chosen = pods.filter((p) => selection.selected.has(podKey(p)))
  const tooMany = chosen.length > MAX_BULK_DELETE
  const checks = tooMany ? [] : chosen
    .map(({ name, namespace }) => actionChecks.delete({ kind: 'Pod', name, namespace }))
    .filter((q) => q !== null)
  const remove = useAccessPermission('write', checks)
  if (chosen.length === 0) return null
  return (
    <Button
      variant="danger"
      icon="trash"
      disabled={tooMany || stale || !remove.allowed}
      title={
        tooMany
          ? t('workloadOps.pods.deleteTooMany', { count: chosen.length, max: MAX_BULK_DELETE })
          : stale
            ? t('workloadOps.pods.deleteStale')
            : remove.reason ?? t('workloadOps.pods.deleteSelectedTitle')
      }
      onClick={() =>
        openOpsDialog({
          type: 'deletePods',
          pods: chosen.map((p) => ({ namespace: p.namespace, name: p.name })),
          onDeleted: selection.clear,
        })
      }
    >
      {t('workloadOps.pods.deleteSelected', { count: chosen.length })}
    </Button>
  )
}

function CreateNamespaceButton() {
  const { t } = useWorkloadsTranslation()
  const write = useAccessPermission('write', actionChecks.createNamespace())
  return (
    <Button variant="secondary" icon="add" disabled={!write.allowed} title={write.reason ?? undefined} onClick={act.createNamespace}>
      {t('workloadOps.namespace.create')}
    </Button>
  )
}

/**
 * List toolbar actions: bulk delete for Pods (not while the list could not
 * be refreshed: `stale`), a new namespace for Namespaces.
 */
export function ListOpsActions({ resource, rows, selection, stale = false }: {
  resource: string
  rows: unknown[]
  selection: PodSelection
  stale?: boolean
}) {
  if (resource === 'Pods') return <DeleteSelectedPods pods={rows as Pod[]} selection={selection} stale={stale} />
  if (resource === 'Namespaces') return <CreateNamespaceButton />
  return null
}
