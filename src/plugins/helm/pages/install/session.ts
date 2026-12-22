import type { HelmChartInfo, HelmChartRef, HelmInstallRequest, HelmInstallResult, HelmUpload } from '../../data'
import type { Preview } from '../../previews'

export type InstallStep = 'chart' | 'values' | 'review'
export type ChartSource = 'repo' | 'oci' | 'upload'

/** The install wizard's state, kept while its tab is open. */
export interface InstallSession {
  failure: unknown
  view: 'manifest' | 'notes'
  step: InstallStep
  source: ChartSource
  /** Chart search of the repository source. */
  query: string
  selected: { repo: string; name: string } | null
  /** Version of the selected repository chart; "" = its latest. */
  version: string
  ociRef: string
  /** "" = the registry's latest version. */
  ociVersion: string
  upload: HelmUpload | null
  /** The chart the values step loaded, and its metadata. */
  chart: HelmChartRef | null
  chartInfo: HelmChartInfo | null
  /** Values being edited, starting from the chart defaults. */
  values: string
  name: string
  namespace: string
  createNamespace: boolean
  /**
   * The last dry run with the inputs it was made for; shown and accepted
   * only while they equal the current inputs (see `installInputs`).
   */
  preview: Preview<InstallInputs, HelmInstallResult> | null
  /**
   * The values step's inputs as they were when the chart defaults were
   * loaded; the tab has unsaved changes while the inputs differ from them.
   */
  baseline: InstallBaseline | null
}

/** What the values step starts from: the chart's defaults and the release name and namespace. */
export type InstallBaseline = Pick<InstallSession, 'values' | 'name' | 'namespace' | 'createNamespace'>

/** Whether the values step's inputs differ from what it started with. */
export function installDirty(s: InstallSession): boolean {
  const base = s.baseline
  if (!base) return false
  return s.values !== base.values || s.name !== base.name || s.namespace !== base.namespace || s.createNamespace !== base.createNamespace
}

/** What an install is made of: the dry run and the real install send exactly these. */
export type InstallInputs = Omit<HelmInstallRequest, 'dryRun'>

/** The inputs of the wizard as they stand; null while no chart is loaded. */
export function installInputs(s: InstallSession): InstallInputs | null {
  if (!s.chart) return null
  return { name: s.name, namespace: s.namespace, createNamespace: s.createNamespace, chart: s.chart, values: s.values }
}

export const initialSession = (namespace: string): InstallSession => ({
  failure: null,
  view: 'manifest',
  step: 'chart',
  source: 'repo',
  query: '',
  selected: null,
  version: '',
  ociRef: '',
  ociVersion: '',
  upload: null,
  chart: null,
  chartInfo: null,
  values: '',
  name: '',
  namespace,
  createNamespace: false,
  preview: null,
  baseline: null,
})

/** The chart the chart step names, or null while it names none. */
export function chartRefOf(s: InstallSession): HelmChartRef | null {
  switch (s.source) {
    case 'repo':
      return s.selected ? { repo: s.selected.repo, name: s.selected.name, version: s.version || undefined } : null
    case 'oci':
      return s.ociRef.trim().startsWith('oci://') ? { ref: s.ociRef.trim(), version: s.ociVersion.trim() || undefined } : null
    case 'upload':
      return s.upload ? { uploadId: s.upload.uploadId } : null
  }
}

/** Release names are DNS names of at most 53 characters (Helm's limit). */
export const RELEASE_NAME = /^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$/
export const NAMESPACE_NAME = /^[a-z0-9]([-a-z0-9]*[a-z0-9])?$/

export function nameError(name: string): 'required' | 'invalid' | null {
  if (!name) return 'required'
  return name.length <= 53 && RELEASE_NAME.test(name) ? null : 'invalid'
}

export function namespaceError(namespace: string): 'required' | 'invalid' | null {
  if (!namespace) return 'required'
  return namespace.length <= 63 && NAMESPACE_NAME.test(namespace) ? null : 'invalid'
}
