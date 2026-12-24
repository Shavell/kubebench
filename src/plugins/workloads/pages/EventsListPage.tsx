import { useMemo, useState } from 'react'
import { useNamespaceNames } from '@/core/namespaceNames'
import { useLayoutStore } from '@/core/store/layoutStore'
import { useContextStore } from '@/core/store/contextStore'
import { refreshData, useProviderQuery, useProviders } from '@/data/DataContext'
import type { TabDescriptor } from '@/core/plugin/types'
import { formatNumber } from '@/i18n/format'
import { EmptyState } from '@/shared/EmptyState'
import { byLastSeen, isWarning, toEventRow, type EventRow } from '@/shared/eventModel'
import { Checkbox } from '@/shared/form'
import { ListFilterBar } from '@/shared/ListFilterBar'
import { useListLimit } from '@/shared/listLimit'
import { ListTruncatedNotice } from '@/shared/ListTruncatedNotice'
import { StaleDataNotice } from '@/shared/StaleDataNotice'
import { Table } from '@/shared/Table'
import { Toolbar } from '@/shared/Toolbar'
import { Unavailable } from '@/shared/Unavailable'
import { useWorkloadsTranslation } from '../i18n'
import { catalogByKey, resourceLabel, withHeaders } from '../resourceCatalog'
import { ResourceDialogs } from '../editing/ResourceDialogs'
import { genericMenu } from '../rowActions'
import { WorkloadOpsDialogs } from '../ops/WorkloadOpsDialogs'
import { EventGroups } from './events/EventGroups'
import { eventColumns } from './events/eventColumns'
import { initialLocalNamespace, listNamespace } from './namespaceFilter'
import { NamespaceFilterSelect } from './NamespaceFilterSelect'
import '@/shared/tabPage.css'
import './events/events.css'

const KEY = 'events'

/** The most events GET /api/events/recent returns (its `limit` bound). */
export const MAX_RECENT_EVENTS = 10_000

function matches(row: EventRow, search: string): boolean {
  const needle = search.toLowerCase()
  return [row.reason, row.message, row.object, row.name].some((text) => text.toLowerCase().includes(needle))
}

/**
 * The cluster's Events: newest first, with a Warning-only filter and a
 * view grouped by reason. `tab.props.warningsOnly` starts with the filter
 * on (the overview's "recent warnings" card opens it that way). It reads
 * the newest LIST_PAGE events (GET /api/events/recent: the server scans
 * every event and keeps only the newest), LIST_PAGE more with each "Load
 * more", up to MAX_RECENT_EVENTS (design §4.4, "Events"); the Warning-only
 * filter is sent to the server, so the limit counts warnings.
 */
export function EventsListPage({ tab }: { tab: TabDescriptor }) {
  const { t } = useWorkloadsTranslation()
  const providers = useProviders()
  const descriptor = catalogByKey.get(KEY)!
  const globalNamespace = useContextStore((s) => s.namespace)
  const [search, setSearch] = useState('')
  /** Page-local namespace filter (namespaceFilter.ts); palette `-n` / `-A` preset it. */
  const [localNs, setLocalNs] = useState(() => initialLocalNamespace(tab.props))
  const [warningsOnly, setWarningsOnly] = useState(tab.props?.warningsOnly === true)
  const [grouped, setGrouped] = useState(false)

  const nsFilter = listNamespace(localNs, globalNamespace)
  const { names: namespaceNames } = useNamespaceNames()
  const { limit, loadMore } = useListLimit(`${KEY}/${nsFilter ?? ''}/${warningsOnly}`)
  // Ages are relative to when the list was read.
  const query = useProviderQuery(
    async (p) => ({
      items: await p.cluster.listRecentEvents({
        limit: Math.min(limit, MAX_RECENT_EVENTS),
        namespace: nsFilter,
        type: warningsOnly ? 'Warning' : undefined,
      }),
      readAt: Date.now(),
    }),
    [nsFilter, limit, warningsOnly],
    { topics: [KEY], namespace: nsFilter },
    { keepOnTransientError: true },
  )

  const all = useMemo(() => {
    const read = query.data
    return read ? read.items.map((o) => toEventRow(o, read.readAt)).sort(byLastSeen) : []
  }, [query.data])

  const label = resourceLabel(KEY)
  if (query.loading && !query.data) {
    return <div className="page-loading">{t('list.loading', { resource: label })}</div>
  }

  const rows = all.filter((row) => (!warningsOnly || isWarning(row)) && (!search || matches(row, search)))
  const warnings = all.filter(isWarning).length

  const openDetail = (row: EventRow) =>
    useLayoutStore.getState().openTab({
      id: `res:${KEY}:${row.namespace || '-'}/${row.name}`,
      title: row.name,
      icon: descriptor.icon,
      kind: 'generic-detail',
      props: { resourceKey: KEY, namespace: row.namespace || null, name: row.name },
    })
  const rowMenu = (row: EventRow, e: React.MouseEvent) =>
    genericMenu(
      e,
      { kind: 'Event', apiVersion: row.source.apiVersion ?? 'v1', namespace: row.namespace || undefined, name: row.name },
      providers,
      row.source,
    )

  const body = () => {
    // A failed request must not pass for an empty list (live mode never shows stand-in data).
    // Events read earlier stay when a refresh fails transiently (the notice above says so).
    if (query.error && !query.data) {
      return (
        <Unavailable
          code={query.errorCode} reasonCode={query.errorReason}
          reason={query.error}
          title={t('list.loadFailed', { resource: label })}
          onRetry={refreshData}
        />
      )
    }
    if (rows.length === 0) {
      return (
        <EmptyState
          icon={warningsOnly ? 'pass' : 'inbox'}
          title={warningsOnly ? t('eventsView.noWarnings') : t('list.empty', { resource: label })}
          hint={search || nsFilter || warningsOnly ? t('list.clearFiltersHint') : undefined}
        />
      )
    }
    return (
      <div className="page__scroll">
        {grouped ? (
          <EventGroups rows={rows} onOpen={openDetail} onContextMenu={rowMenu} />
        ) : (
          <Table
            columns={withHeaders(eventColumns)}
            rows={rows}
            rowKey={(row) => row.key}
            onRowClick={openDetail}
            onRowContextMenu={rowMenu}
          />
        )}
      </div>
    )
  }

  const scopedTitle = nsFilter ? `${label} · ${nsFilter}` : label

  return (
    <div className="page">
      <Toolbar title={scopedTitle}>
        <ListFilterBar
          search={search}
          onSearch={setSearch}
          filtersActive={Boolean(localNs)}
          summary={t('list.summary', { shown: formatNumber(rows.length), total: formatNumber(all.length) })}
        >
          <NamespaceFilterSelect
            value={localNs}
            onChange={setLocalNs}
            globalNamespace={globalNamespace}
            namespaces={namespaceNames}
          />
        </ListFilterBar>
        <Checkbox
          className="events-toolbar__toggle"
          checked={warningsOnly}
          onChange={setWarningsOnly}
          label={t('eventsView.warningsOnly', { count: warnings, value: formatNumber(warnings) })}
        />
        <Checkbox
          className="events-toolbar__toggle"
          checked={grouped}
          onChange={setGrouped}
          label={t('eventsView.groupByReason')}
        />
      </Toolbar>
      <StaleDataNotice stale={query.stale} error={query.error} lastSuccessAt={query.lastSuccessAt} onRetry={refreshData} />
      <ListTruncatedNotice
        truncated={query.data?.items.truncated}
        loaded={all.length}
        onLoadMore={limit < MAX_RECENT_EVENTS ? loadMore : undefined}
      />
      {body()}
      <ResourceDialogs />
      <WorkloadOpsDialogs />
    </div>
  )
}
