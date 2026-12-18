import { useEffect, useState, useSyncExternalStore } from 'react'
import { useTranslation } from 'react-i18next'
import { PLATFORM_NS } from '@/core/locales'
import { reasonText } from '@/core/reasons'
import { clusterPin } from '@/data/clusterPin'
import { dataMode, dataModeFromInfo, setDataMode } from '@/data/mode'
import { refreshData, useProviders } from '@/data/DataContext'
import { errorMessage, isApiError, onSessionLost, type ApiErrorCode } from '@/data/apiClient'
import { Button } from '@/shared/Button'
import { Dialog } from '@/shared/Dialog'

/**
 * Tells the user when the server ends the session mid-use (it expired, was
 * revoked by a password change elsewhere, or a password change is now
 * required) instead of letting every request fail one by one. Continuing
 * reloads the app, which then shows the sign-in or password screen.
 */
export function SessionGuard() {
  const { t } = useTranslation(PLATFORM_NS)
  const changedTo = useSyncExternalStore(clusterPin.subscribe, clusterPin.changedTo)
  const [lost, setLost] = useState<ApiErrorCode | null>(null)

  useEffect(() => onSessionLost((code) => setLost((current) => current ?? code)), [])

  if (!lost) return changedTo === null ? null : <ClusterChanged name={changedTo} />
  const passwordChange = lost === 'password_change_required'
  return (
    <Dialog
      open
      role="alertdialog"
      size="small"
      icon={passwordChange ? 'key' : 'account'}
      title={passwordChange ? t('session.passwordChangeTitle') : t('session.lostTitle')}
      description={passwordChange ? t('session.passwordChangeHint') : t('session.lostHint')}
      onClose={() => setLost(null)}
      footer={
        <>
          <Button variant="secondary" onClick={() => setLost(null)}>
            {t('session.later')}
          </Button>
          <Button onClick={() => window.location.reload()} data-autofocus="">
            {passwordChange ? t('session.continue') : t('session.signInAgain')}
          </Button>
        </>
      }
    />
  )
}

function ClusterChanged({ name }: { name: string }) {
  const { t } = useTranslation(PLATFORM_NS)
  const { inventory, session, updateCapabilities } = useProviders()
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [gone, setGone] = useState(false)
  const id = clusterPin.id()

  const switchBack = async () => {
    if (id == null) return
    setBusy(true)
    setError('')
    try {
      await inventory.activateCluster(id)
      // Another window could switch again before the session is refreshed.
      const info = await session.info()
      if (!info.cluster) {
        setGone(true)
        return
      }
      if (info.cluster.id !== id) {
        clusterPin.changed(info.cluster.name)
        return
      }
      if (dataMode.mode === 'live') updateCapabilities?.(info.capabilities)
      setDataMode(dataModeFromInfo(dataMode.mode, info))
      clusterPin.restored()
      refreshData()
    } catch (err) {
      if (isApiError(err) && err.status === 404) setGone(true)
      else setError(errorMessage(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Dialog
      open
      role="alertdialog"
      size="small"
      title={t('session.clusterChanged')}
      description={reasonText('cluster.changed', { cluster: name }, name)}
      busy={busy}
      footer={
        <>
          {id != null && !gone && (
            <Button variant="secondary" disabled={busy} onClick={switchBack}>
              {t('session.switchBack')}
            </Button>
          )}
          <Button disabled={busy} onClick={() => window.location.reload()} data-autofocus="">
            {t('session.reload')}
          </Button>
        </>
      }
    >
      {(gone || error) && <p role="alert">{gone ? t('session.clusterGone') : error}</p>}
    </Dialog>
  )
}
