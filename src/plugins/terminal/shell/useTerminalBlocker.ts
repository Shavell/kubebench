import { useTranslation } from 'react-i18next'
import { PLATFORM_NS } from '@/core/locales'
import { useAccessPermission } from '@/core/clusterAccess'
import { reasonText } from '@/core/reasons'
import type { ApiErrorCode } from '@/data/apiClient'
import { useDataMode } from '@/data/mode'

export interface TerminalBlocker {
  /** Selects the explanation of <Unavailable>. */
  code: ApiErrorCode
  reason: string
}

/**
 * Why no terminal can be opened on the active cluster, or null: shells
 * need the exec permission and, in live mode, the cluster's exec
 * capability (whether KubeBench's credentials may exec at all). With
 * impersonation (design §7.20) the capability is the user's, and, given
 * the Pod's namespace, the cluster's RBAC must allow exec there.
 */
export function useTerminalBlocker(namespace?: string): TerminalBlocker | null {
  const { t } = useTranslation(PLATFORM_NS)
  const exec = useAccessPermission(
    'exec',
    namespace === undefined ? null : { verb: 'create', resource: 'pods', subresource: 'exec', namespace },
  )
  const mode = useDataMode()
  if (!exec.allowed) {
    return { code: exec.code, reason: exec.reason }
  }
  // A refused impersonation explains itself better than the missing
  // capabilities it leaves behind.
  if (mode.clusterErrorReason?.startsWith('impersonation.')) {
    return {
      code: 'capability_unavailable',
      reason: reasonText(mode.clusterErrorReason, mode.clusterErrorParams, mode.clusterError ?? ''),
    }
  }
  // An impersonated user's probe covers only some namespaces; given the
  // Pod's, the access review above has the exact answer.
  const reviewed = mode.impersonation !== undefined && namespace !== undefined
  if (mode.mode === 'live' && mode.capabilities && !mode.capabilities.exec && !reviewed) {
    // Not checked yet (design §7.16): the server probes again, and the
    // session follows its result (core/session/capabilityRetry).
    if (mode.capabilities.probeIncomplete) {
      return { code: 'capability_unchecked', reason: t('errors.capabilityUnchecked.exec') }
    }
    return {
      code: 'capability_unavailable',
      reason: mode.impersonation
        ? t('errors.capabilityImpersonated.exec', { user: mode.impersonation.user })
        : t('errors.capability.exec'),
    }
  }
  return null
}
