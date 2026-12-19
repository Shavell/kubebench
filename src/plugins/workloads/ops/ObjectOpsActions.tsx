import { actionChecks, useAccessPermission } from '@/core/clusterAccess'
import { useProviders } from '@/data/DataContext'
import type { KubeObject } from '@/data/types'
import { Button } from '@/shared/Button'
import { useWorkloadsTranslation } from '../i18n'
import * as act from './actions'
import { isRestartableObject, isScalableObject, isSuspended } from './targets'
import { useBusy } from './useBusy'

/**
 * Generic detail toolbar: restart (StatefulSet, DaemonSet), scale
 * (StatefulSet, ReplicaSet), trigger and suspend (CronJob). Other kinds
 * get nothing.
 */
export function ObjectOpsActions({ kind, obj }: { kind: string; obj: KubeObject }) {
  const { t } = useWorkloadsTranslation()
  const ref = { kind, namespace: obj.metadata?.namespace, name: obj.metadata?.name }
  const trigger = useAccessPermission('write', kind === 'CronJob' ? actionChecks.trigger(ref) : null)
  const scale = useAccessPermission('write', isScalableObject(kind) ? actionChecks.scale(ref) : null)
  const change = kind === 'CronJob' ? actionChecks.suspend(ref) : isRestartableObject(kind) ? actionChecks.restart(ref) : null
  const write = useAccessPermission('write', change)
  const { workloadOps } = useProviders()
  const [busy, run] = useBusy()
  const common = (access: typeof write) => ({ variant: 'secondary' as const, disabled: !access.allowed || busy, title: access.reason ?? undefined })

  if (kind === 'CronJob') {
    const suspended = isSuspended(obj)
    return (
      <>
        <Button {...common(trigger)} icon="play" onClick={() => run(() => act.triggerCronJob(workloadOps, obj))}>
          {t('workloadOps.cronjob.trigger')}
        </Button>
        <Button
          {...common(write)}
          icon={suspended ? 'debug-continue' : 'debug-pause'}
          onClick={() => run(() => act.toggleSuspend(workloadOps, obj))}
        >
          {t(suspended ? 'workloadOps.cronjob.resume' : 'workloadOps.cronjob.suspend')}
        </Button>
      </>
    )
  }
  return (
    <>
      {isRestartableObject(kind) && (
        <Button {...common(write)} icon="sync" onClick={() => run(() => act.restartWorkload(workloadOps, kind, obj))}>
          {t('common.restart')}
        </Button>
      )}
      {isScalableObject(kind) && (
        <Button {...common(scale)} icon="arrow-both" onClick={() => act.scaleWorkload(kind, obj)}>
          {t('workloadOps.workload.scale')}
        </Button>
      )}
    </>
  )
}
