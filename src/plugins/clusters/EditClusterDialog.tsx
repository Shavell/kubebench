import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { refreshSession } from '@/core/session/refreshSession'
import { isApiError } from '@/data/apiClient'
import { refreshData, useProviders } from '@/data/DataContext'
import { DEFAULT_IMPERSONATION, isServerFile, MAX_ALLOWED_NAMESPACES, MAX_CLUSTER_NAME_LENGTH, normalizeAllowedNamespaces } from '@/data/rules'
import type { ClusterEntry, ClusterEnvironment, ClusterUpdate } from '@/data/types'
import { Button } from '@/shared/Button'
import { Dialog } from '@/shared/Dialog'
import { ErrorNotice } from '@/shared/ErrorNotice'
import { Checkbox, Field, Select, TextInput } from '@/shared/form'
import { notify } from '@/shared/notify'
import { CloudCredentialsFields } from './CloudCredentialsFields'
import { credentialProblems, emptyDraft, modesFor, toCredentials } from './cloudCredentials'
import { changedImpersonation, prefixProblems } from './impersonation'
import { ImpersonationFields } from './ImpersonationFields'
import { CLUSTERS_NS } from './namespace'

const ENVIRONMENTS: readonly ClusterEnvironment[] = ['', 'development', 'staging', 'production']

/**
 * Admin: rename a cluster, tag its environment, or make it read-only
 * (PATCH /api/clusters/{id}). Only changed fields are sent. When it is the
 * active cluster, the session is re-read so the status bar and the
 * permission gates follow at once.
 */
export function EditClusterDialog({ cluster, onClose }: { cluster: ClusterEntry & { id: number }; onClose: () => void }) {
  const { t } = useTranslation(CLUSTERS_NS)
  const providers = useProviders()
  const { inventory } = providers
  const [name, setName] = useState(cluster.name)
  const [environment, setEnvironment] = useState<ClusterEnvironment>(cluster.environment ?? '')
  const [readOnly, setReadOnly] = useState(Boolean(cluster.readOnly))
  // Offered when the credential cannot list namespaces (design §7.16).
  const storedNamespaces = cluster.allowedNamespaces ?? []
  const [namespacesText, setNamespacesText] = useState(storedNamespaces.join(', '))
  // Cloud credentials (design §7.12) apply to kubeconfigs that sign in to EKS, GKE or AKS.
  const stored = cluster.cloudCredentials
  const cloudSignIn = Boolean(cluster.cloudAuth || stored)
  const [credentials, setCredentials] = useState(() => emptyDraft(stored ? 'keep' : 'server'))
  // Kubernetes impersonation per user (design §7.20); bookmarks have no connection.
  const storedImpersonation = { ...DEFAULT_IMPERSONATION, ...cluster.impersonation }
  const [impersonation, setImpersonation] = useState(storedImpersonation)
  const impersonationInvalid = Object.keys(prefixProblems(impersonation)).length > 0
  const [attempted, setAttempted] = useState(false)
  const [nameTaken, setNameTaken] = useState(false)
  const [busy, setBusy] = useState(false)
  const [failure, setFailure] = useState<unknown>(null)

  const trimmed = name.trim()
  const nameError =
    !trimmed || trimmed.length > MAX_CLUSTER_NAME_LENGTH
      ? t('form.errors.name', { max: MAX_CLUSTER_NAME_LENGTH })
      : nameTaken
        ? t('form.errors.nameTaken')
        : null
  const credentialIssues = credentialProblems(t, credentials)
  const allowed = normalizeAllowedNamespaces(namespacesText.split(/[\s,]+/))
  const namespacesError =
    allowed.invalid !== undefined
      ? t('form.errors.namespace', { namespace: allowed.invalid })
      : allowed.names.length > MAX_ALLOWED_NAMESPACES
        ? t('form.errors.tooManyNamespaces', { max: MAX_ALLOWED_NAMESPACES })
        : null

  const submit = async () => {
    setAttempted(true)
    if (nameError || namespacesError || impersonationInvalid || Object.keys(credentialIssues).length > 0) return
    const update: ClusterUpdate = {}
    if (trimmed !== cluster.name) update.name = trimmed
    if (environment !== (cluster.environment ?? '')) update.environment = environment
    if (readOnly !== Boolean(cluster.readOnly)) update.readOnly = readOnly
    if (allowed.names.join(',') !== storedNamespaces.join(',')) update.allowedNamespaces = allowed.names
    const impersonationChange = changedImpersonation(storedImpersonation, impersonation)
    if (impersonationChange) update.impersonation = impersonationChange
    const nextCredentials = toCredentials(credentials)
    // "Server identity" only changes something when credentials are stored.
    if (nextCredentials || (nextCredentials === null && stored)) update.credentials = nextCredentials
    if (Object.keys(update).length === 0) {
      onClose()
      return
    }
    setBusy(true)
    setFailure(null)
    try {
      await inventory.updateCluster(cluster.id, update)
    } catch (err) {
      setBusy(false)
      if (isApiError(err, 'conflict')) setNameTaken(true)
      else setFailure(err)
      return
    }
    // The capability gates first: the refreshed views may need a new credential's.
    if (cluster.active) await refreshSession(providers).catch((err: unknown) => notify.error(err))
    refreshData()
    notify.success(t('edit.done', { name: trimmed }))
    onClose()
  }

  return (
    <Dialog
      open
      icon="edit"
      title={t('edit.title', { name: cluster.name })}
      busy={busy}
      onClose={onClose}
      onSubmit={() => void submit()}
      footer={
        <>
          <Button variant="secondary" onClick={onClose} disabled={busy}>
            {t('actions.cancel')}
          </Button>
          <Button type="submit" busy={busy} disabled={Boolean(nameError || namespacesError)}>
            {t('edit.submit')}
          </Button>
        </>
      }
    >
      <Field label={t('form.name')} error={nameError} required>
        <TextInput
          value={name}
          onChange={(value) => {
            setName(value)
            setNameTaken(false)
          }}
          monospace
          disabled={busy}
        />
      </Field>
      <Field label={t('form.environment')} help={t('form.environmentHelp')}>
        <Select
          value={environment}
          onChange={setEnvironment}
          disabled={busy}
          options={ENVIRONMENTS.map((value) => ({
            value,
            label: value ? t(`environment.${value}`) : t('environment.none'),
          }))}
        />
      </Field>
      <Checkbox
        checked={readOnly}
        onChange={setReadOnly}
        disabled={busy}
        label={t('form.readOnly')}
        description={t('form.readOnlyHelp')}
      />
      <Field label={t('form.allowedNamespaces')} help={t('form.allowedNamespacesHelp')} error={namespacesError}>
        <TextInput
          value={namespacesText}
          onChange={setNamespacesText}
          placeholder={t('form.allowedNamespacesPlaceholder')}
          monospace
          disabled={busy}
        />
      </Field>
      {cluster.source !== 'address' && (
        <ImpersonationFields value={impersonation} onChange={setImpersonation} disabled={busy} showProblems />
      )}
      {cloudSignIn && (
        <CloudCredentialsFields
          draft={credentials}
          onChange={setCredentials}
          modes={modesFor(cluster.cloudAuth, stored ? ['keep', 'server'] : ['server'])}
          problems={attempted ? credentialIssues : {}}
          disabled={busy}
          stored={stored}
          serverFile={isServerFile(cluster.origin)}
        />
      )}
      <ErrorNotice error={failure} />
    </Dialog>
  )
}
