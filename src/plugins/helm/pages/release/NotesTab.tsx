import { useTranslation } from 'react-i18next'
import { useAccessPermission } from '@/core/clusterAccess'
import { usePluginQuery } from '@/data/pluginData'
import { EmptyState } from '@/shared/EmptyState'
import { Unavailable } from '@/shared/Unavailable'
import { helmData, type HelmReleaseDetail } from '../../data'
import { NS } from '../../i18n'

/**
 * Notes tab: the latest revision's NOTES.txt. It is rendered from the
 * values, so reading it needs exec, like the values.
 */
export function NotesTab({ release }: { release: HelmReleaseDetail }) {
  const { t } = useTranslation(NS)
  // The notes live in the release's Secret: with impersonation the
  // cluster's RBAC must let the user read it (design §7.20).
  const exec = useAccessPermission('exec', { verb: 'get', resource: 'secrets', namespace: release.namespace })
  if (!exec.allowed) {
    return <Unavailable compact code={exec.code} reason={exec.reason} hint={t('release.notes.execRequired')} />
  }
  return <ReleaseNotes release={release} />
}

function ReleaseNotes({ release }: { release: HelmReleaseDetail }) {
  const { t } = useTranslation(NS)
  const { namespace, name, revision } = release
  const notes = usePluginQuery(() => helmData().getNotes(namespace, name), [namespace, name, revision])

  if (notes.error) return <Unavailable compact code={notes.errorCode} reasonCode={notes.errorReason} reason={notes.error} />
  if (notes.data === null) return <div className="page-loading">{t('release.notes.loading')}</div>
  if (!notes.data) return <EmptyState icon="note" title={t('release.notes.none')} />
  return <pre className="helm-notes">{notes.data}</pre>
}
