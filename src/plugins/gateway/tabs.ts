import { openYamlTab } from '@/core/plugin/editorTabs'
import { openInSideGroup } from '@/core/plugin/sideGroup'
import { useLayoutStore } from '@/core/store/layoutStore'
import { NS, translate } from './i18n'

/**
 * Editor tabs of the Gateway API plugin, and the tab kinds of other
 * plugins it opens objects in (design §7 tab kind contract), so it never
 * imports them.
 */

export const TAB_KINDS = {
  classes: 'gateway-classes',
  gateways: 'gateway-gateways',
  gateway: 'gateway-detail',
  routes: 'gateway-routes',
  route: 'gateway-route',
  grants: 'gateway-referencegrants',
  tlsPolicies: 'gateway-backendtlspolicies',
} as const

export const ICON = 'radio-tower'

function openList(kind: string, titleKey: string, icon: string, props?: Record<string, unknown>, id = kind): void {
  useLayoutStore.getState().openTab({ id, title: translate(titleKey), titleKey, titleNs: NS, icon, kind, props })
}

export const openClasses = () => openList(TAB_KINDS.classes, 'classes.title', 'symbol-class')
export const openGateways = () => openList(TAB_KINDS.gateways, 'gateways.title', ICON)
export const openGrants = () => openList(TAB_KINDS.grants, 'grants.title', 'pass')
export const openTlsPolicies = () => openList(TAB_KINDS.tlsPolicies, 'tlsPolicies.title', 'lock')

/** Id of the routes tab of one route resource ("httproutes"), or of all routes. */
export const routesTabId = (resource?: string) => `${TAB_KINDS.routes}:${resource ?? 'all'}`

/** Routes of one served route resource, or of every route kind. */
export function openRoutes(resource?: string): void {
  openList(TAB_KINDS.routes, resource ? `routes.titles.${resource}` : 'routes.title', 'arrow-swap', { resource }, routesTabId(resource))
}

export const gatewayTabId = (namespace: string, name: string) => `${TAB_KINDS.gateway}:${namespace}/${name}`

export function openGateway(namespace: string, name: string): void {
  useLayoutStore.getState().openTab({
    id: gatewayTabId(namespace, name), title: name, icon: ICON, kind: TAB_KINDS.gateway, props: { namespace, name },
  })
}

export const routeTabId = (resource: string, namespace: string, name: string) => `${TAB_KINDS.route}:${resource}/${namespace}/${name}`

export function openRoute(resource: string, namespace: string, name: string): void {
  useLayoutStore.getState().openTab({
    id: routeTabId(resource, namespace, name), title: name, icon: 'arrow-swap', kind: TAB_KINDS.route,
    props: { resource, namespace, name },
  })
}

/** Opens an object's YAML in the resource editor, where it can be edited (with the editor's permission gates). */
export function openYaml(apiVersion: string, kind: string, namespace: string, name: string): void {
  openYamlTab({ apiVersion, kind, namespace: namespace || undefined, name })
}

/** Opens a Service's rich detail page (the workloads plugin's `workloads-detail`). */
export function openService(namespace: string, name: string): void {
  useLayoutStore.getState().openTab({
    id: `service:${namespace}/${name}`, title: name, icon: 'plug', kind: 'workloads-detail',
    props: { kind: 'Service', namespace, name },
  })
}

/**
 * Opens a Service in the service browser (`service-browser` in the side
 * editor group, design §7.14), with the id that plugin's own action uses,
 * so the same tab is focused.
 */
export function openServiceBrowser(namespace: string, name: string): void {
  openInSideGroup({
    id: `service-browser:services/${namespace}/${name}`,
    title: translate('backends.browserTab', { name }),
    icon: 'globe',
    kind: 'service-browser',
    props: { kind: 'services', namespace, name },
  })
}
