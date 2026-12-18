import { useEffect, useState } from 'react'
import { usePermission } from '@/core/permissions'
import { useLayoutStore } from '@/core/store/layoutStore'
import { useTabSession } from '@/core/store/tabSessions'
import { refreshData, useProviderQuery, useProviders } from '@/data/DataContext'
import type { ObjectRef } from '@/data/types'
import { Button } from '@/shared/Button'
import { CodeEditor } from '@/shared/editor/CodeEditor'
import { DiffEditor } from '@/shared/editor/DiffEditor'
import { copyText, downloadText } from '@/shared/fileActions'
import { Checkbox } from '@/shared/form'
import { Icon } from '@/shared/Icon'
import { notify } from '@/shared/notify'
import { Toolbar } from '@/shared/Toolbar'
import { Unavailable } from '@/shared/Unavailable'
import { ApplyResults } from './ApplyResults'
import { outcomeFailed, summarize, useApplyRunner, type ApplyOutcome } from './applyRunner'
import { afterApply } from './applyFinish'
import { DiscardDialog } from './DiscardDialog'
import { useEditorTranslation } from './i18n'
import './editor.css'

type Mode = 'view' | 'edit' | 'review'

interface YamlSession {
  mode: Mode
  /** Viewing option; editing always starts from the neat YAML. */
  neat: boolean
  /** The neat YAML editing started from, its resourceVersion, and the edited text. */
  base: string
  baseVersion?: string
  draft: string
  /** The base was replaced by the server's current version after the edit was refused as stale. */
  rebased?: boolean
  outcome: ApplyOutcome | null
}

const newSession = (): YamlSession => ({ mode: 'view', neat: false, base: '', draft: '', outcome: null })

/**
 * The YAML of a cluster object (design §7.2): view it in full or neat,
 * copy or download it; edit it, review the diff against the live object,
 * dry run and apply it. The edit is sent as the changes from the YAML
 * editing started from (a merge patch, like kubectl edit), so a removed
 * field is removed and fields left alone keep their live values.
 * Unapplied edits survive tab switches and mark the tab dirty, so closing
 * it asks first.
 */
export function ResourceYamlEditor({ tabId, target }: { tabId: string; target: ObjectRef }) {
  const { t } = useEditorTranslation()
  const { cluster } = useProviders()
  const write = usePermission('write')
  const setTabDirty = useLayoutStore((s) => s.setTabDirty)
  const { session, update, busy, start } = useTabSession<YamlSession, 'load' | 'dryRun' | 'apply'>(tabId, newSession)
  const { mode, neat, base, baseVersion, draft, rebased, outcome } = session
  const { runEdit } = useApplyRunner()
  const starting = busy === 'load'
  const [discarding, setDiscarding] = useState(false)
  const [reloading, setReloading] = useState(false)

  const editing = mode !== 'view'
  const dirty = editing && draft !== base
  useEffect(() => setTabDirty(tabId, dirty), [tabId, dirty, setTabDirty])

  const targetKey = `${target.apiVersion}/${target.kind}/${target.namespace ?? ''}/${target.name}`
  const wantNeat = editing || neat
  const live = useProviderQuery((p) => p.cluster.getYaml(target, { neat: wantNeat }), [targetKey, wantNeat])
  const isSecret = target.apiVersion === 'v1' && target.kind === 'Secret'

  const startEditing = async () => {
    const operation = start('load')
    if (!operation) return
    try {
      const doc = await cluster.getYamlDocument(target, { neat: true })
      operation.finish({ mode: 'edit', base: doc.yaml, baseVersion: doc.resourceVersion, draft: doc.yaml, rebased: false, outcome: null })
    } catch (err) {
      if (operation.finish()) notify.error(err)
    }
  }

  const stopEditing = () => update({ mode: 'view', base: '', baseVersion: undefined, draft: '', rebased: false, outcome: null })

  const dryRun = async () => {
    const operation = start('dryRun')
    if (operation) operation.finish({ outcome: await runEdit(target, base, draft, true, baseVersion) })
  }

  /**
   * After an edit was refused because the object changed on the server:
   * start again from its current version, keeping the text (to review it
   * against that version) or discarding it.
   */
  const rebase = async (keepDraft: boolean) => {
    const operation = start('load')
    if (!operation) return
    try {
      const doc = await cluster.getYamlDocument(target, { neat: true })
      const updated = operation.finish({
        mode: keepDraft ? 'review' : 'edit',
        base: doc.yaml,
        baseVersion: doc.resourceVersion,
        draft: keepDraft ? draft : doc.yaml,
        rebased: keepDraft,
        outcome: null,
      })
      if (updated) refreshData()
    } catch (err) {
      if (operation.finish()) notify.error(err)
    }
  }

  const apply = async () => {
    const sent = draft
    const operation = start('apply')
    if (!operation) return
    const result = await runEdit(target, base, draft, false, baseVersion)
    const finish = afterApply(sent, operation.read(), outcomeFailed(result))
    if (finish === 'ignore') return
    if (finish === 'failed') {
      operation.finish({ outcome: result })
      return
    }
    notify.success(t('yaml.applied', { name: target.name }), { detail: summarize(result.results, false) })
    if (finish === 'close') {
      operation.finish({ mode: 'view', base: '', baseVersion: undefined, draft: '', rebased: false, outcome: result })
      return
    }
    // The text changed after it was sent: keep it, as changes against the object as it is now.
    try {
      const doc = await cluster.getYamlDocument(target, { neat: true })
      const updated = operation.finish({
        mode: 'review',
        base: doc.yaml,
        baseVersion: doc.resourceVersion,
        rebased: true,
        outcome: null,
      })
      if (updated) refreshData()
    } catch (err) {
      if (operation.finish()) notify.error(err)
    }
  }

  const locked = busy !== null

  const shownText = editing ? draft : (live.data ?? '')
  const title = target.namespace ? `${target.kind} · ${target.namespace} / ${target.name}` : `${target.kind} · ${target.name}`

  const toolbar = (
    <Toolbar title={title}>
      {mode === 'view' && (
        <>
          <div className="kb-yaml__options">
            <Checkbox checked={neat} onChange={(on) => update({ neat: on })} label={t('yaml.neat')} title={t('yaml.neatHint')} />
          </div>
          <Button variant="secondary" icon="refresh" onClick={refreshData} title={t('yaml.reloadHint')}>
            {t('yaml.reload')}
          </Button>
        </>
      )}
      <Button variant="secondary" icon="copy" disabled={!shownText} onClick={() => void copyText(shownText)}>
        {t('common.copy')}
      </Button>
      <Button
        variant="secondary"
        icon="desktop-download"
        disabled={!shownText}
        onClick={() => downloadText(`${target.name}.yaml`, shownText)}
      >
        {t('common.download')}
      </Button>
      {mode === 'view' && (
        <Button icon="edit" busy={starting} disabled={!live.data} title={t('yaml.editHint')} onClick={startEditing}>
          {t('yaml.edit')}
        </Button>
      )}
      {editing && (
        <>
          <Button variant="secondary" onClick={() => (dirty ? setDiscarding(true) : stopEditing())} disabled={locked}>
            {t('yaml.cancel')}
          </Button>
          {mode === 'review' && (
            <Button variant="secondary" icon="arrow-left" disabled={locked} onClick={() => update({ mode: 'edit' })}>
              {t('yaml.backToEdit')}
            </Button>
          )}
          <Button variant="secondary" icon="beaker" busy={busy === 'dryRun'} disabled={locked} onClick={dryRun}>
            {t('yaml.dryRun')}
          </Button>
          {mode === 'edit' ? (
            <Button
              icon="diff"
              disabled={!dirty}
              title={dirty ? undefined : t('yaml.noChanges')}
              onClick={() => update({ mode: 'review' })}
            >
              {t('yaml.review')}
            </Button>
          ) : (
            <Button
              icon="cloud-upload"
              busy={busy === 'apply'}
              disabled={!write.allowed || locked}
              title={write.reason ?? undefined}
              onClick={() => void apply()}
            >
              {t('yaml.apply')}
            </Button>
          )}
        </>
      )}
    </Toolbar>
  )

  const body = () => {
    if (!editing && live.error) {
      return <Unavailable code={live.errorCode} reasonCode={live.errorReason} reason={live.error} title={t('yaml.loadFailed', { name: target.name })} onRetry={refreshData} />
    }
    if (!editing && !live.data) return <div className="page-loading">{t('yaml.loading', { name: target.name })}</div>
    if (mode === 'review') {
      return (
        <DiffEditor
          original={base}
          modified={draft}
          readOnly={locked}
          onChange={(text) => update({ draft: text })}
          originalTitle={t('yaml.live')}
          modifiedTitle={t('yaml.edited')}
        />
      )
    }
    return (
      <CodeEditor
        value={shownText}
        readOnly={!editing}
        onChange={editing ? (text) => update({ draft: text }) : undefined}
        minimap
        ariaLabel={t('yaml.ariaLabel', { name: target.name })}
      />
    )
  }

  return (
    <div className="kb-yaml">
      {toolbar}
      {editing && (
        <div className={isSecret ? 'kb-yaml__banner kb-yaml__banner--warning' : 'kb-yaml__banner'}>
          <Icon name={isSecret ? 'warning' : 'info'} size={14} />
          <span>
            {isSecret
              ? t('yaml.secretHint')
              : mode === 'review'
                ? rebased
                  ? t('yaml.rebasedHint')
                  : t('yaml.reviewHint')
                : t('yaml.editHintBanner')}
          </span>
        </div>
      )}
      <div className="kb-yaml__editor">{body()}</div>
      {outcome && (
        <ApplyResults
          outcome={outcome}
          onChanged={
            editing ? { review: () => void rebase(true), reload: () => (dirty ? setReloading(true) : void rebase(false)), busy: locked } : undefined
          }
          onDismiss={() => update({ outcome: null })}
        />
      )}
      <DiscardDialog
        open={discarding}
        title={t('yaml.discardTitle')}
        message={t('yaml.discardMessage', { name: target.name })}
        confirmLabel={t('yaml.discard')}
        onConfirm={stopEditing}
        onClose={() => setDiscarding(false)}
      />
      <DiscardDialog
        open={reloading}
        title={t('yaml.discardTitle')}
        message={t('yaml.reloadMessage', { name: target.name })}
        confirmLabel={t('apply.changedReload')}
        onConfirm={() => void rebase(false)}
        onClose={() => setReloading(false)}
      />
    </div>
  )
}
