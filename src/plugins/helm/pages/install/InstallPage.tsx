import clsx from 'clsx'
import { useCallback, useEffect } from 'react'
import { useTranslation } from 'react-i18next'
import { usePermission } from '@/core/permissions'
import type { TabDescriptor } from '@/core/plugin/types'
import { ALL_NAMESPACES, useContextStore } from '@/core/store/contextStore'
import { useLayoutStore } from '@/core/store/layoutStore'
import { useTabSession } from '@/core/store/tabSessions'
import { refreshData } from '@/data/DataContext'
import { Button } from '@/shared/Button'
import { CodeEditor } from '@/shared/editor/CodeEditor'
import { ErrorNotice } from '@/shared/ErrorNotice'
import { Icon } from '@/shared/Icon'
import { notify } from '@/shared/notify'
import { Tabs } from '@/shared/Tabs'
import { Toolbar } from '@/shared/Toolbar'
import { helmData } from '../../data'
import { NS } from '../../i18n'
import { openReleaseTab } from '../../tabs'
import { ChartStep } from './ChartStep'
import { previewFor } from '../../previews'
import {
  chartRefOf,
  initialSession,
  installDirty,
  installInputs,
  nameError,
  namespaceError,
  type InstallSession,
  type InstallStep,
} from './session'
import { ValuesStep } from './ValuesStep'
import '@/shared/tabPage.css'
import '../../helm.css'

type Operation = 'next' | 'dryRun' | 'install'
const STEPS: InstallStep[] = ['chart', 'values', 'review']

/**
 * The install wizard (design §7.4): chart (repository search and version,
 * OCI reference or uploaded .tgz) → values from the chart defaults → dry
 * run (manifest and notes, nothing created) → install.
 */
export function InstallPage({ tab }: { tab: TabDescriptor }) {
  const { t } = useTranslation(NS)
  const write = usePermission('write')
  const closeTab = useLayoutStore((s) => s.closeTab)
  const setTabDirty = useLayoutStore((s) => s.setTabDirty)
  const contextNamespace = useContextStore((s) => s.namespace)
  const { session, update, busy, start } = useTabSession<InstallSession, Operation>(tab.id, () =>
    initialSession(contextNamespace === ALL_NAMESPACES ? 'default' : contextNamespace),
  )
  const { failure, view } = session

  // Edited values (or name, namespace) ask before the tab closes; a failed
  // dry run or install keeps them unsaved.
  const dirty = installDirty(session)
  useEffect(() => setTabDirty(tab.id, dirty), [tab.id, dirty, setTabDirty])

  const change = useCallback(
    (patch: Partial<InstallSession>) => {
      update({ ...patch, failure: null, preview: null }, session.step === 'chart' ? 'next' : 'dryRun')
    },
    [update, session.step],
  )

  const attempt = async (kind: Operation, action: (finish: (patch?: Partial<InstallSession>) => boolean) => Promise<void>) => {
    const operation = start(kind, { failure: null })
    if (!operation) return
    try {
      await action(operation.finish)
    } catch (err) {
      operation.finish({ failure: err })
    }
  }

  const chart = chartRefOf(session)

  // Chart → values: load the chart's defaults as the starting values.
  const toValues = () =>
    attempt('next', async (finish) => {
      if (!chart) return void finish()
      const loaded = await helmData().chartValues(chart)
      const name = session.name || loaded.chart.name
      const { namespace, createNamespace } = session
      finish({
        step: 'values',
        chart,
        chartInfo: loaded.chart,
        values: loaded.values,
        name,
        preview: null,
        baseline: { values: loaded.values, name, namespace, createNamespace },
      })
    })

  // The preview made for the inputs on screen, if any. One made for other
  // inputs (they changed while the dry run was running) is never shown.
  const inputs = installInputs(session)
  const preview = inputs ? previewFor(session.preview, inputs) : null
  const result = preview?.result ?? null
  // The review needs its preview; without one the values step is shown again.
  const step = session.step === 'review' && !result ? 'values' : session.step

  const dryRun = () =>
    attempt('dryRun', async (finish) => {
      // The values step installs the chart it loaded the defaults of.
      if (!inputs) throw new Error('no chart loaded')
      const answer = await helmData().install({ ...inputs, dryRun: true })
      finish({ preview: { inputs, result: answer }, step: 'review', view: 'manifest' })
    })

  // Installs exactly what was previewed.
  const install = () =>
    attempt('install', async (finish) => {
      if (!preview) return void finish()
      const installed = await helmData().install({ ...preview.inputs, dryRun: false })
      if (!finish()) return
      notify.success(t('install.done', { name: installed.release.name, namespace: installed.release.namespace }))
      refreshData()
      openReleaseTab(installed.release.namespace, installed.release.name)
      // Installed: nothing is lost by closing, so the close does not ask.
      setTabDirty(tab.id, false)
      closeTab(tab.id)
    })

  const stepIndex = STEPS.indexOf(step)
  const valuesReady = !nameError(session.name) && !namespaceError(session.namespace)
  // The server connects to whatever host an OCI reference names, so
  // loading one needs write, like the dry run and the install (§7.4).
  const nextDenied = chart !== null && 'ref' in chart && !write.allowed

  return (
    <div className="page">
      <Toolbar title={t('install.title')} />
      <ol className="helm-steps" aria-label={t('install.steps.label')}>
        {STEPS.map((step, i) => (
          <li
            key={step}
            className={clsx('helm-steps__step', i === stepIndex && 'helm-steps__step--active', i < stepIndex && 'helm-steps__step--done')}
            aria-current={i === stepIndex ? 'step' : undefined}
          >
            {i < stepIndex ? <Icon name="check" size={12} /> : <span>{i + 1}</span>}
            {t(`install.steps.${step}`)}
          </li>
        ))}
      </ol>
      <div className="helm-detail">
        {step === 'chart' && (
          <div className="helm-pane__scroll">
            <ChartStep session={session} change={change} />
          </div>
        )}
        {step === 'values' && <ValuesStep session={session} change={change} />}
        {step === 'review' && result && (
          <div className="helm-detail">
            <div className="helm-pane__controls helm-muted">
              {t('install.review.hint', { name: session.name, namespace: session.namespace })}
            </div>
            <Tabs
              tabs={[
                { id: 'manifest' as const, label: t('install.review.manifest'), icon: 'file-code' },
                { id: 'notes' as const, label: t('install.review.notes'), icon: 'note' },
              ]}
              active={view}
              onChange={(view) => update({ view })}
            >
              {view === 'manifest' ? (
                <div className="helm-pane__editor">
                  <CodeEditor value={result.manifest} readOnly ariaLabel={t('install.review.manifest')} />
                </div>
              ) : (
                <pre className="helm-notes">{result.notes || t('release.notes.none')}</pre>
              )}
            </Tabs>
          </div>
        )}
      </div>
      {failure !== null && (
        <div className="helm-pane__controls">
          <ErrorNotice error={failure} />
        </div>
      )}
      <div className="helm-footer">
        {stepIndex > 0 && (
          <Button variant="secondary" icon="arrow-left" disabled={busy !== null} onClick={() => change({ step: STEPS[stepIndex - 1] })}>
            {t('install.back')}
          </Button>
        )}
        {step === 'chart' && (
          <Button
            icon="arrow-right"
            busy={busy === 'next'}
            disabled={!chart || nextDenied || busy !== null}
            title={nextDenied ? (write.reason ?? undefined) : undefined}
            onClick={() => void toValues()}
          >
            {t('install.next')}
          </Button>
        )}
        {step === 'values' && (
          <Button
            icon="beaker"
            busy={busy === 'dryRun'}
            disabled={!write.allowed || !valuesReady || busy !== null}
            title={write.reason ?? undefined}
            onClick={() => void dryRun()}
          >
            {t('install.dryRun')}
          </Button>
        )}
        {step === 'review' && (
          <Button
            icon="cloud-download"
            busy={busy === 'install'}
            disabled={!write.allowed || !preview || busy !== null}
            title={write.reason ?? undefined}
            onClick={() => void install()}
          >
            {t('install.install')}
          </Button>
        )}
      </div>
    </div>
  )
}
