import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { openYamlTab } from '@/core/plugin/editorTabs'
import { resourceActionItems } from '@/core/plugin/resourceActions'
import { usePermission } from '@/core/permissions'
import { useProviderQuery, useProviders } from '@/data/DataContext'
import type { TabDescriptor } from '@/core/plugin/types'
import { CORE_NS } from '@/i18n'
import { Badge } from '@/shared/Badge'
import { Checkbox } from '@/shared/form'
import { showContextMenu } from '@/shared/contextMenu'
import { copyMenuItems } from '@/shared/copyActions'
import { Table, type Column } from '@/shared/Table'
import { Toolbar } from '@/shared/Toolbar'
import { useListLimit } from '@/shared/listLimit'
import { ListTruncatedNotice } from '@/shared/ListTruncatedNotice'
import { EmptyState } from '@/shared/EmptyState'
import { Unavailable } from '@/shared/Unavailable'
import { ScaleDialog } from '@/shared/ScaleDialog'
import type { CustomResource } from '@/data/types'
import { NS } from '../i18n'
import { printerColumns, printerSortValue } from '../printerColumns'
import '@/shared/tabPage.css'
import '../crd.css'

export function CustomResourceListPage({ tab }: { tab: TabDescriptor }) {
  const { t } = useTranslation(NS)
  const crdName = tab.props?.crdName as string
  const providers = useProviders()
  // Like `kubectl get -o wide`: printer columns of priority > 0 on request.
  const [wide, setWide] = useState(false)
  const [scaling, setScaling] = useState<CustomResource | null>(null)
  const write = usePermission('write')

  const definitions = useProviderQuery((p) => p.crd.listCrds(), [], { topics: ['customresourcedefinitions.apiextensions.k8s.io'] })
  const { limit, loadMore } = useListLimit(crdName)
  const { data, loading, error, errorCode, errorReason } = useProviderQuery(
    (p) => p.crd.listCustomResources(crdName, { limit }),
    [crdName, limit],
    // A CRD's name (<plural>.<group>) is the watch topic of its resources.
    { topics: [crdName] },
  )

  const crd = definitions.data?.find((c) => c.name === crdName)
  if (definitions.error || (!definitions.loading && !crd)) {
    return (
      <Unavailable code={definitions.errorCode} reasonCode={definitions.errorReason}
        reason={definitions.error} title={t('definitions.unavailable')} />
    )
  }
  // A refresh keeps showing the rows it replaces.
  if (!crd || (loading && !data)) {
    return <div className="page-loading">{t('instances.loading', { crd: crdName })}</div>
  }

  const rows = data ?? []
  // The CRD's printer columns; their headers are the CRD's own column names.
  const { shown: shownColumns, hasWide } = printerColumns(crd, rows, wide)

  const columns: Column<CustomResource>[] = [
    { key: 'name', header: t('common.name', { ns: CORE_NS }), render: (r) => r.name, sortValue: (r) => r.name },
    {
      key: 'ns',
      header: t('common.namespace', { ns: CORE_NS }),
      render: (r) => r.namespace ?? '—',
      sortValue: (r) => r.namespace ?? '',
    },
    { key: 'status', header: t('common.status', { ns: CORE_NS }), render: (r) => <Badge>{r.status}</Badge> },
    ...shownColumns.map((col): Column<CustomResource> => {
      const sortKey = printerSortValue(col)
      return {
        key: `extra:${col.name}`,
        header: col.name,
        render: (r) => r.extra[col.name] ?? '—',
        sortValue: sortKey && ((r) => sortKey(r.extra[col.name])),
      }
    }),
    { key: 'age', header: t('common.age', { ns: CORE_NS }), render: (r) => r.age },
  ]

  // The editor's YAML tab (view, edit, apply), once the CRD's group and version are known.
  const viewYaml = (r: CustomResource) => {
    openYamlTab({ apiVersion: `${crd.group}/${crd.versions[0]}`, kind: crd.kind, namespace: r.namespace, name: r.name })
  }

  // Scale (write) for kinds whose listed version has a scale subresource, like the workloads' Scale…;
  // a cluster-scoped kind is scaled without a namespace.
  const canScale = !!crd.scale && write.allowed

  // YAML, copy name/YAML, Scale and the actions other plugins contribute for this kind (design §6.4).
  const rowMenu = (r: CustomResource, e: React.MouseEvent) => {
    const ref = {
      kind: crd.kind,
      apiVersion: `${crd.group}/${crd.versions[0]}`,
      namespace: r.namespace,
      name: r.name,
    }
    showContextMenu(e, [
      { label: t('instances.viewYaml'), icon: 'file-code', onClick: () => viewYaml(r) },
      ...(canScale ? [{ label: t('instances.scale'), icon: 'arrow-both', onClick: () => setScaling(r) }] : []),
      ...copyMenuItems(ref, providers.cluster),
      ...resourceActionItems(ref),
    ])
  }

  const content = error ? (
    <Unavailable code={errorCode} reasonCode={errorReason} reason={error} title={t('instances.unavailable')} />
  ) : rows.length === 0 ? (
    <EmptyState icon="inbox" title={t('instances.empty')} />
  ) : (
    <div className="page__scroll">
      <Table
        columns={columns}
        rows={rows}
        rowKey={(r) => `${r.namespace ?? '-'}/${r.name}`}
        onRowClick={viewYaml}
        onRowContextMenu={rowMenu}
      />
    </div>
  )

  return (
    <div className="page">
      <Toolbar title={`${crd.kind} · ${crdName}`}>
        {hasWide && <Checkbox className="crd-toolbar-check" checked={wide} onChange={setWide} label={t('instances.allColumns')} />}
      </Toolbar>
      {!error && <ListTruncatedNotice truncated={data?.truncated} loaded={rows.length} onLoadMore={loadMore} />}
      {content}
      {scaling && (
        <ScaleDialog
          kind={crd.kind}
          apiVersion={`${crd.group}/${crd.versions[0]}`}
          target={{ namespace: crd.scope === 'Namespaced' ? (scaling.namespace ?? '') : '', name: scaling.name }}
          replicas={scaling.replicas ?? null}
          onClose={() => setScaling(null)}
        />
      )}
    </div>
  )
}

