import type { ReactNode } from 'react'
import { refreshData, type QueryState } from '@/data/DataContext'
import { EmptyState } from '@/shared/EmptyState'
import { Unavailable } from '@/shared/Unavailable'

interface QueryBodyProps<T> {
  query: QueryState<T[]>
  unavailable: string
  loading: string
  empty: string
  emptyIcon: string
  children: (rows: T[]) => ReactNode
}

/** The loading, unavailable and empty states of a list page; `children` renders the rows. */
export function QueryBody<T>({ query, unavailable, loading, empty, emptyIcon, children }: QueryBodyProps<T>) {
  if (query.error) {
    return (
      <Unavailable
        code={query.errorCode}
        reasonCode={query.errorReason}
        reason={query.error}
        title={unavailable}
        onRetry={refreshData}
      />
    )
  }
  if (!query.data) return <div className="page-loading">{loading}</div>
  if (query.data.length === 0) return <EmptyState icon={emptyIcon} title={empty} />
  return <>{children(query.data)}</>
}
