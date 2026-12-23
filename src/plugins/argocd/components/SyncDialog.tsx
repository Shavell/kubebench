import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { refreshData } from '@/data/DataContext'
import { Button } from '@/shared/Button'
import { ConfirmDialog } from '@/shared/ConfirmDialog'
import { Dialog } from '@/shared/Dialog'
import { ErrorNotice } from '@/shared/ErrorNotice'
import { Checkbox, Field, TextInput } from '@/shared/form'
import { notify } from '@/shared/notify'
import { argoCd } from '../data'
import type { ArgoApplicationDetail, ArgoSyncRequest } from '../data/types'
import { NS } from '../i18n'
import { StateBadge } from './StatusBadges'
import { effectiveSelection, resourceKey } from './syncSelection'

/** Sync options offered as checkboxes, besides the ones the application sets. */
/** The sync option that makes Argo CD replace resources (delete and create them where needed). */
const REPLACE = 'Replace=true'

const COMMON_OPTIONS = [
  'CreateNamespace=true',
  'ServerSideApply=true',
  'ApplyOutOfSyncOnly=true',
  'PruneLast=true',
  'Replace=true',
]

interface SyncDialogProps {
  app: ArgoApplicationDetail
  onClose: () => void
}

/**
 * Sync request (design §7.5): revision, prune, dry run, sync options
 * (preset from the application, sent only when changed) and an optional
 * selection of resources. A real sync that can delete resources (prune, or
 * Replace=true whether chosen here or set on the application) asks first,
 * by name on a production cluster.
 */
export function SyncDialog({ app, onClose }: SyncDialogProps) {
  const { t } = useTranslation(NS)
  const appOptions = app.syncPolicy.syncOptions
  const [revision, setRevision] = useState('')
  const [prune, setPrune] = useState(false)
  const [dryRun, setDryRun] = useState(false)
  const [options, setOptions] = useState<ReadonlySet<string>>(() => new Set(appOptions))
  const [selective, setSelective] = useState(false)
  const [selected, setSelected] = useState<ReadonlySet<string>>(() => new Set(app.resources.map(resourceKey)))
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<unknown>(null)
  /** A sync that can delete resources, waiting for the confirmation. */
  const [pending, setPending] = useState<ArgoSyncRequest | null>(null)

  const multiSource = app.sourceCount > 1
  const allOptions = [...new Set([...appOptions, ...COMMON_OPTIONS])]
  const toggle = (set: ReadonlySet<string>, value: string, on: boolean) => {
    const next = new Set(set)
    if (on) next.add(value)
    else next.delete(value)
    return next
  }
  const optionsChanged = options.size !== appOptions.length || appOptions.some((o) => !options.has(o))
  const chosen = selective ? effectiveSelection(app.resources, selected) : []
  const nothingSelected = selective && chosen.length === 0

  const send = async (request: ArgoSyncRequest) => {
    await argoCd().syncApplication(app.namespace, app.name, request)
    notify.success(t(request.dryRun ? 'sync.startedDryRun' : 'sync.started', { name: app.name }))
    refreshData()
    onClose()
  }

  const submit = async () => {
    if (nothingSelected) return
    const request: ArgoSyncRequest = {
      revision: revision.trim() || undefined,
      prune,
      dryRun,
      // Keep the application's options unless the user changed them (the backend copies them in).
      syncOptions: optionsChanged ? allOptions.filter((o) => options.has(o)) : undefined,
      resources: selective
        ? chosen.map((r) => ({ group: r.group, kind: r.kind, namespace: r.namespace, name: r.name }))
        : undefined,
    }
    // Without its own options the request syncs with the application's.
    const replace = (request.syncOptions ?? appOptions).includes(REPLACE)
    if (!dryRun && (prune || replace)) {
      setPending(request)
      return
    }
    setBusy(true)
    setError(null)
    try {
      await send(request)
    } catch (err) {
      setError(err)
      setBusy(false)
    }
  }

  const pendingReplace = pending ? (pending.syncOptions ?? appOptions).includes(REPLACE) : false

  return (
    <>
      <Dialog
        open
        size="large"
        icon="sync"
        title={t('sync.title', { name: app.name })}
        description={t('sync.description')}
        busy={busy}
        onClose={onClose}
        onSubmit={submit}
        footer={
          <>
            <Button variant="secondary" disabled={busy} onClick={onClose}>
              {t('sync.cancel')}
            </Button>
            <Button type="submit" icon="sync" busy={busy} disabled={nothingSelected}>
              {dryRun ? t('sync.submitDryRun') : t('sync.submit')}
            </Button>
          </>
        }
      >
        <Field
          label={t('sync.revision')}
          help={multiSource ? t('sync.revisionMultiSource') : t('sync.revisionHelp', { target: app.targetRevision || 'HEAD' })}
        >
          <TextInput
            value={revision}
            onChange={setRevision}
            monospace
            placeholder={app.targetRevision || 'HEAD'}
            disabled={multiSource || busy}
          />
        </Field>
        <div className="argocd-dialog-row">
          <Checkbox checked={prune} onChange={setPrune} disabled={busy} label={t('sync.prune')} description={t('sync.pruneHelp')} />
          <Checkbox checked={dryRun} onChange={setDryRun} disabled={busy} label={t('sync.dryRun')} description={t('sync.dryRunHelp')} />
        </div>
        <div className="detail__section">{t('sync.options')}</div>
        <div className="argocd-options">
          {allOptions.map((option) => (
            <Checkbox
              key={option}
              checked={options.has(option)}
              onChange={(on) => setOptions((s) => toggle(s, option, on))}
              disabled={busy}
              label={<code>{option}</code>}
            />
          ))}
        </div>
        <div className="detail__section">{t('sync.resources')}</div>
        <Checkbox
          checked={selective}
          onChange={setSelective}
          disabled={busy || app.resources.length === 0}
          label={t('sync.selective')}
          description={t('sync.selectiveHelp')}
        />
        {selective && (
          <div className="argocd-resource-pick" role="group" aria-label={t('sync.resources')}>
            {app.resources.map((r) => (
              <Checkbox
                key={resourceKey(r)}
                checked={selected.has(resourceKey(r))}
                onChange={(on) => setSelected((s) => toggle(s, resourceKey(r), on))}
                disabled={busy}
                label={
                  <span className="argocd-resource-pick__label">
                    <span>{`${r.kind} ${r.namespace ? `${r.namespace}/` : ''}${r.name}`}</span>
                    <StateBadge value={r.status} />
                  </span>
                }
              />
            ))}
            {nothingSelected && <div className="argocd-muted">{t('sync.noneSelected')}</div>}
          </div>
        )}
        <ErrorNotice error={error} />
      </Dialog>
      <ConfirmDialog
        open={pending !== null}
        danger
        title={t('sync.confirm.title', { name: app.name })}
        message={t('sync.confirm.message')}
        confirmLabel={t('sync.submit')}
        confirmPhrase={`${app.namespace}/${app.name}`}
        onConfirm={() => (pending ? send(pending) : undefined)}
        onClose={() => setPending(null)}
      >
        <ul className="argocd-confirm-effects">
          {pending?.prune && <li>{t('sync.confirm.prune', { label: t('sync.prune') })}</li>}
          {pendingReplace && <li>{t('sync.confirm.replace', { option: REPLACE })}</li>}
        </ul>
      </ConfirmDialog>
    </>
  )
}
