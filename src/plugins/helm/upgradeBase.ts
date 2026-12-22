/**
 * The revision an upgrade starts from. Free of imports, so that
 * `node --test` can load it; the shapes are those of HelmRevision and
 * HelmReleaseDetail (data/types.ts).
 */
export interface BaseRevision {
  revision: number
  status: string
  updated: string
  description: string
  chart: string
  chartVersion: string
  appVersion: string
}

/**
 * The revision an upgrade of release starts from, by Helm's rule (and the
 * backend's, `upgradeBase` in backend/internal/plugins/helm): the latest
 * revision when it is deployed, otherwise the last deployed one; with none
 * deployed, the latest. After a failed upgrade that is the deployed
 * revision, not the failed one. A pending latest revision is returned as
 * is: Helm refuses to upgrade it. `history` is newest first.
 */
export function upgradeBase(release: BaseRevision & { history?: BaseRevision[] }): BaseRevision {
  const latest: BaseRevision = release.history?.[0] ?? {
    revision: release.revision,
    status: release.status,
    updated: release.updated,
    description: release.description,
    chart: release.chart,
    chartVersion: release.chartVersion,
    appVersion: release.appVersion,
  }
  if (latest.status === 'deployed' || latest.status.startsWith('pending')) return latest
  return release.history?.find((r: BaseRevision) => r.status === 'deployed') ?? latest
}
