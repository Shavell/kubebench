import { useEffect } from 'react'
import { useTranslation } from 'react-i18next'
import { usePermission } from '@/core/permissions'
import type { TabDescriptor } from '@/core/plugin/types'
import { useLayoutStore } from '@/core/store/layoutStore'
import { useTabSession } from '@/core/store/tabSessions'
import { refreshData } from '@/data/DataContext'
import { usePluginQuery } from '@/data/pluginData'
import { Button } from '@/shared/Button'
import { CodeEditor } from '@/shared/editor/CodeEditor'
import { DiffEditor } from '@/shared/editor/DiffEditor'
import { ErrorNotice } from '@/shared/ErrorNotice'
import { Checkbox, Select } from '@/shared/form'
import { notify } from '@/shared/notify'
import { Tabs } from '@/shared/Tabs'
import { Toolbar } from '@/shared/Toolbar'
import { Unavailable } from '@/shared/Unavailable'
import { helmData, type HelmChartResult, type HelmUpgradeRequest, type HelmUpgradeResult } from '../data'
import { NS } from '../i18n'
import { previewFor, type Preview } from '../previews'
import { openReleaseTab } from '../tabs'
import { upgradeBase } from '../upgradeBase'
import '@/shared/tabPage.css'
import '../helm.css'

interface UpgradeSession {
  failure: unknown
  /** Repository to take the chart from; "" keeps the release's current chart. */
  repo: string
  version: string
  /** The values being edited; null until the release's values are loaded. */
  values: string | null
  reuseValues: boolean
  view: 'values' | 'diff' | 'notes'
  /** The last dry run with its inputs; shown only while they equal the current inputs. */
  preview: Preview<UpgradeInputs, HelmUpgradeResult> | null
  /**
   * The inputs as first shown: the release's values when they were first
   * loaded (a later reload never replaces them), the current chart and no
   * reuse. The tab has unsaved changes while the inputs differ from them.
   */
  baseline: Pick<UpgradeSession, 'values' | 'repo' | 'version' | 'reuseValues'> | null
}

function upgradeDirty(s: UpgradeSession): boolean {
  const base = s.baseline
  if (!base) return false
  return s.values !== base.values || s.repo !== base.repo || s.version !== base.version || s.reuseValues !== base.reuseValues
}

/** What an upgrade is made of: the dry run and the real upgrade send exactly these. */
type UpgradeInputs = Omit<HelmUpgradeRequest, 'dryRun'>

/**
 * Upgrade of one release (design §7.4): pick the chart version from an
 * added repository (or keep the current chart), edit the values, review
 * the dry run's manifest diff, then upgrade.
 */
export function UpgradePage({ tab }: { tab: TabDescriptor }) {
  const { t } = useTranslation(NS)
  const namespace = tab.props?.namespace as string
  const name = tab.props?.name as string
  const write = usePermission('write')
  const closeTab = useLayoutStore((s) => s.closeTab)
  const setTabDirty = useLayoutStore((s) => s.setTabDirty)
  const { session, update, busy, start } = useTabSession<UpgradeSession, 'dryRun' | 'upgrade'>(tab.id, () => ({
    failure: null,
    repo: '',
    version: '',
    values: null,
    reuseValues: false,
    view: 'values',
    preview: null,
    baseline: null,
  }))
  const { failure } = session

  // Edited inputs ask before the tab closes; a failed dry run or upgrade keeps them unsaved.
  const dirty = upgradeDirty(session)
  useEffect(() => setTabDirty(tab.id, dirty), [tab.id, dirty, setTabDirty])

  const release = usePluginQuery(() => helmData().getRelease(namespace, name), [namespace, name])
  // Helm upgrades from the last deployed revision, which after a failed
  // upgrade is not the latest: the editor starts from its values.
  const base = release.data ? upgradeBase(release.data) : null
  const baseRevision = base?.revision ?? null
  const currentValues = usePluginQuery(
    async () => (baseRevision === null ? null : helmData().getValues(namespace, name, { revision: baseRevision })),
    [namespace, name, baseRevision],
  )
  const chartName = release.data?.chart
  const charts = usePluginQuery(
    async () => (chartName ? (await helmData().searchCharts(chartName)).filter((c) => c.name === chartName) : []),
    [chartName],
  )

  // The editor starts from the base revision's user values.
  useEffect(() => {
    if (session.values === null && currentValues.data != null) {
      const values = currentValues.data
      update({ values, baseline: { values, repo: '', version: '', reuseValues: false } })
    }
  }, [session.values, currentValues.data, update])

  if (!release.data || !base) {
    if (release.error) return <Unavailable code={release.errorCode} reasonCode={release.errorReason} reason={release.error} onRetry={refreshData} />
    return <div className="page-loading">{t('release.loading', { name: `${namespace}/${name}` })}</div>
  }
  const current = release.data
  const sources: HelmChartResult[] = charts.data ?? []
  const source = sources.find((c) => c.repo === session.repo)
  const values = session.values ?? ''

  const change = (patch: Partial<UpgradeSession>) => {
    update({ ...patch, failure: null, preview: null, view: 'values' }, 'dryRun')
  }

  const inputs: UpgradeInputs = {
    chart: source ? { repo: source.repo, name: source.name, version: session.version || source.version } : undefined,
    values,
    reuseValues: session.reuseValues,
  }
  // The dry run made for the inputs on screen, if any. One made for other
  // inputs (they changed while it was running) is never shown. An upgrade
  // needs no preview; it sends the inputs on screen, which are the
  // previewed ones whenever a preview is shown.
  const result = previewFor(session.preview, inputs)?.result ?? null

  const run = async (dryRun: boolean) => {
    const operation = start(dryRun ? 'dryRun' : 'upgrade', { failure: null })
    if (!operation) return
    try {
      const answer = await helmData().upgrade(namespace, name, { ...inputs, dryRun })
      if (dryRun) {
        operation.finish({ preview: { inputs, result: answer }, view: 'diff' })
      } else if (operation.finish()) {
        notify.success(t('upgrade.done', { name, revision: answer.release.revision }))
        refreshData()
        openReleaseTab(namespace, name)
        // Upgraded: nothing is lost by closing, so the close does not ask.
        setTabDirty(tab.id, false)
        closeTab(tab.id)
      }
    } catch (err) {
      operation.finish({ failure: err })
    }
  }

  const sourceOptions = [
    { value: '', label: t('upgrade.currentChart', { chart: `${base.chart}-${base.chartVersion}` }) },
    ...sources.map((c) => ({ value: c.repo, label: `${c.repo}/${c.name}` })),
  ]
  const versionOptions = (source?.versions ?? []).map((v) => ({
    value: v.version,
    label:
      v.version === base.chartVersion
        ? t('upgrade.versionCurrent', { version: v.version, appVersion: v.appVersion })
        : t('upgrade.versionOption', { version: v.version, appVersion: v.appVersion }),
  }))

  return (
    <div className="page">
      <Toolbar title={t('upgrade.title', { name: `${namespace}/${name}` })}>
        <Button
          variant="secondary"
          icon="beaker"
          busy={busy === 'dryRun'}
          disabled={!write.allowed || busy !== null || session.values === null}
          title={write.reason ?? undefined}
          onClick={() => void run(true)}
        >
          {t('upgrade.dryRun')}
        </Button>
        <Button
          icon="arrow-circle-up"
          busy={busy === 'upgrade'}
          disabled={!write.allowed || busy !== null || session.values === null}
          title={write.reason ?? undefined}
          onClick={() => void run(false)}
        >
          {t('upgrade.upgrade')}
        </Button>
      </Toolbar>
      <div className="helm-pane__controls">
        <label>
          {t('upgrade.chart')}
          <Select
            value={session.repo}
            options={sourceOptions}
            onChange={(repo) => change({ repo, version: sources.find((c) => c.repo === repo)?.version ?? '' })}
          />
        </label>
        {source && (
          <label>
            {t('upgrade.version')}
            <Select value={session.version || source.version} options={versionOptions} onChange={(version) => change({ version })} />
          </label>
        )}
        <Checkbox
          checked={session.reuseValues}
          onChange={(reuseValues) => change({ reuseValues })}
          label={t('upgrade.reuseValues')}
          title={t('upgrade.reuseValuesHint')}
        />
        {charts.data && sources.length === 0 && <span className="helm-muted">{t('upgrade.noRepoChart', { chart: current.chart })}</span>}
      </div>
      {base.revision !== current.revision && (
        <div className="helm-pane__controls helm-muted">
          {t('upgrade.baseNotice', { latest: current.revision, status: current.status, base: base.revision, baseStatus: base.status })}
        </div>
      )}
      {failure !== null && (
        <div className="helm-pane__controls">
          <ErrorNotice error={failure} />
        </div>
      )}
      <div className="helm-detail">
        <Tabs
          tabs={[
            { id: 'values' as const, label: t('upgrade.tabs.values'), icon: 'settings' },
            { id: 'diff' as const, label: t('upgrade.tabs.diff'), icon: 'diff', disabled: !result },
            { id: 'notes' as const, label: t('upgrade.tabs.notes'), icon: 'note', disabled: !result },
          ]}
          active={result ? session.view : 'values'}
          onChange={(view) => update({ view })}
        >
          {(!result || session.view === 'values') && (
            <div className="helm-pane">
              <div className="helm-pane__controls helm-muted">
                {session.reuseValues ? t('upgrade.valuesMergeHint') : t('upgrade.valuesReplaceHint')}
              </div>
              <div className="helm-pane__editor">
                {session.values === null && currentValues.error ? (
                  <Unavailable compact code={currentValues.errorCode} reasonCode={currentValues.errorReason} reason={currentValues.error} />
                ) : session.values === null ? (
                  <div className="page-loading">{t('release.values.loading')}</div>
                ) : (
                  <CodeEditor value={values} onChange={(text) => change({ values: text })} ariaLabel={t('upgrade.valuesAria', { name })} />
                )}
              </div>
            </div>
          )}
          {result && session.view === 'diff' && (
            <div className="helm-pane">
              <div className="helm-pane__controls helm-muted">
                {result.manifest === result.currentManifest
                  ? t('upgrade.noChanges')
                  : t('upgrade.diffHint', { from: result.baseRevision, to: result.release.revision })}
              </div>
              <div className="helm-pane__editor">
                <DiffEditor
                  original={result.currentManifest}
                  modified={result.manifest}
                  originalTitle={t('upgrade.currentManifest', { revision: result.baseRevision, status: result.baseStatus })}
                  modifiedTitle={t('upgrade.newManifest')}
                />
              </div>
            </div>
          )}
          {result && session.view === 'notes' && <pre className="helm-notes">{result.notes || t('release.notes.none')}</pre>}
        </Tabs>
      </div>
    </div>
  )
}
