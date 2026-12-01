import { useTranslation } from 'react-i18next'
import { useLayoutStore } from '@/core/store/layoutStore'
import { usePluginQuery } from '@/data/pluginData'
import { SidebarErrors } from '@/shared/SidebarErrors'
import { Tree, type TreeNode } from '@/shared/Tree'
import { gatewayData } from './data'
import type { Gateway } from './data/types'
import { NS } from './i18n'
import { topicsWithRoutes, useKinds } from './pages/useKinds'
import {
  gatewayTabId,
  ICON,
  openClasses,
  openGateway,
  openGateways,
  openGrants,
  openRoutes,
  openTlsPolicies,
  routesTabId,
  TAB_KINDS,
} from './tabs'

/** Codicon of a Gateway by its Programmed condition, so problems stand out. */
function gatewayIcon(g: Gateway): string {
  switch (g.programmed) {
    case 'True':
      return 'pass'
    case 'False':
      return 'error'
  }
  return 'circle-outline'
}

/** Classes, Gateways (with their status), one entry per served route kind, grants and TLS policies. */
export function GatewaySidebar() {
  const { t } = useTranslation(NS)
  const activeTabId = useLayoutStore((s) => s.activeTabId)
  const kinds = useKinds()
  const gateways = usePluginQuery(() => gatewayData().listGateways(), [], { topics: topicsWithRoutes(kinds.data, ['gateways']) })
  const served = new Set((kinds.data ?? []).map((k) => k.resource))
  const byId = new Map((gateways.data ?? []).map((g) => [gatewayTabId(g.namespace, g.name), g]))
  const routeKinds = (kinds.data ?? []).filter((k) => k.route)

  // Node ids equal the ids of the tabs they open, so the open tab is highlighted.
  const nodes: TreeNode[] = [
    { id: TAB_KINDS.classes, label: t('sidebar.classes'), icon: 'symbol-class' },
    {
      id: TAB_KINDS.gateways,
      label: t('sidebar.gateways'),
      icon: ICON,
      count: gateways.data?.length,
      children: (gateways.data ?? []).map((g) => ({
        id: gatewayTabId(g.namespace, g.name),
        label: g.name,
        description: g.namespace,
        icon: gatewayIcon(g),
      })),
    },
    {
      id: routesTabId(),
      label: t('sidebar.routes'),
      icon: 'arrow-swap',
      children: routeKinds.map((k) => ({ id: routesTabId(k.resource), label: t(`routes.titles.${k.resource}`, { defaultValue: k.kind }), icon: 'arrow-right' })),
    },
    ...(served.has('referencegrants') ? [{ id: TAB_KINDS.grants, label: t('sidebar.grants'), icon: 'pass' }] : []),
    ...(served.has('backendtlspolicies') ? [{ id: TAB_KINDS.tlsPolicies, label: t('sidebar.tlsPolicies'), icon: 'lock' }] : []),
  ]

  return (
    <>
      <Tree
        key={routeKinds.map((k) => k.resource).join('|')}
        nodes={nodes}
        selectedId={activeTabId}
        defaultExpanded={[TAB_KINDS.gateways, routesTabId()]}
        onSelect={(node) => {
          const g = byId.get(node.id)
          const route = routeKinds.find((k) => routesTabId(k.resource) === node.id)
          if (g) openGateway(g.namespace, g.name)
          else if (route) openRoutes(route.resource)
          else if (node.id === TAB_KINDS.classes) openClasses()
          else if (node.id === TAB_KINDS.gateways) openGateways()
          else if (node.id === routesTabId()) openRoutes()
          else if (node.id === TAB_KINDS.grants) openGrants()
          else if (node.id === TAB_KINDS.tlsPolicies) openTlsPolicies()
        }}
      />
      <SidebarErrors errors={[kinds, gateways]} />
    </>
  )
}
