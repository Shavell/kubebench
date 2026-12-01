import { lazyComponent } from '@/core/plugin/lazyComponent'
import type { PluginManifest } from '@/core/plugin/types'
import { localeBundles } from '@/i18n/bundles'
import { GatewaySidebar } from './GatewaySidebar'
import { NS } from './i18n'
import { ICON, openClasses, openGateways, openRoutes, TAB_KINDS } from './tabs'

// Tab pages load on first use (separate chunks), keeping the main bundle small.
const BackendTLSPoliciesPage = lazyComponent(() => import('./pages/BackendTLSPoliciesPage').then((m) => m.BackendTLSPoliciesPage))
const GatewayClassesPage = lazyComponent(() => import('./pages/GatewayClassesPage').then((m) => m.GatewayClassesPage))
const GatewayDetailPage = lazyComponent(() => import('./pages/GatewayDetailPage').then((m) => m.GatewayDetailPage))
const GatewaysPage = lazyComponent(() => import('./pages/GatewaysPage').then((m) => m.GatewaysPage))
const ReferenceGrantsPage = lazyComponent(() => import('./pages/ReferenceGrantsPage').then((m) => m.ReferenceGrantsPage))
const RouteDetailPage = lazyComponent(() => import('./pages/RouteDetailPage').then((m) => m.RouteDetailPage))
const RoutesPage = lazyComponent(() => import('./pages/RoutesPage').then((m) => m.RoutesPage))

/**
 * Gateway API (design §7.18). Needs the `gateway` backend plugin: on
 * clusters that do not serve Gateways the plugin is hidden and the
 * Extensions view shows why. Read-only; objects open in the resource
 * editor, Service backends in the workloads detail page and the service
 * browser. Display strings are i18n keys in the plugin's namespace.
 */
export const gatewayPlugin: PluginManifest = {
  id: NS,
  name: 'manifest.name',
  description: 'manifest.description',
  category: 'tools',
  backendPlugin: NS,
  locales: localeBundles(import.meta.glob('./locales/*.json', { eager: true, import: 'default' })),
  activityBar: { icon: ICON, tooltip: 'manifest.tooltip' },
  sidebar: { id: 'gateway-explorer', title: 'manifest.sidebarTitle', component: GatewaySidebar },
  tabRenderers: [
    { kind: TAB_KINDS.classes, component: GatewayClassesPage },
    { kind: TAB_KINDS.gateways, component: GatewaysPage },
    { kind: TAB_KINDS.gateway, component: GatewayDetailPage },
    { kind: TAB_KINDS.routes, component: RoutesPage },
    { kind: TAB_KINDS.route, component: RouteDetailPage },
    { kind: TAB_KINDS.grants, component: ReferenceGrantsPage },
    { kind: TAB_KINDS.tlsPolicies, component: BackendTLSPoliciesPage },
  ],
  commands: [
    { id: 'gateway.openGateways', title: 'commands.openGateways', icon: ICON, run: openGateways },
    { id: 'gateway.openRoutes', title: 'commands.openRoutes', icon: 'arrow-swap', run: () => openRoutes() },
    { id: 'gateway.openClasses', title: 'commands.openClasses', icon: 'symbol-class', run: openClasses },
  ],
}
