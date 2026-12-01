import { lazyComponent } from '@/core/plugin/lazyComponent'
import type { PluginManifest } from '@/core/plugin/types'
import { localeBundles } from '@/i18n/bundles'
import { AdmissionSidebar } from './AdmissionSidebar'
import { NS } from './i18n'
import { ICON, openOverview, TAB_KINDS } from './tabs'

// Tab pages load on first use (separate chunks), keeping the main bundle small.
const OverviewPage = lazyComponent(() => import('./pages/OverviewPage').then((m) => m.OverviewPage))
const PolicyDetailPage = lazyComponent(() => import('./pages/PolicyDetailPage').then((m) => m.PolicyDetailPage))

/**
 * Admission (design §7.18): the webhook configurations next to the
 * policies the cluster enforces at admission (ValidatingAdmissionPolicies,
 * MutatingAdmissionPolicies, Kyverno, Gatekeeper), read-only. Policies
 * open in the resource editor; the webhook lists are the resource
 * browser's. Display strings are i18n keys in the plugin's namespace.
 */
export const admissionPlugin: PluginManifest = {
  id: NS,
  name: 'manifest.name',
  description: 'manifest.description',
  category: 'security',
  backendPlugin: NS,
  locales: localeBundles(import.meta.glob('./locales/*.json', { eager: true, import: 'default' })),
  activityBar: { icon: ICON, tooltip: 'manifest.tooltip' },
  sidebar: { id: 'admission-explorer', title: 'manifest.sidebarTitle', component: AdmissionSidebar },
  tabRenderers: [
    { kind: TAB_KINDS.overview, component: OverviewPage },
    { kind: TAB_KINDS.policy, component: PolicyDetailPage },
  ],
  commands: [{ id: 'admission.openOverview', title: 'commands.openOverview', icon: ICON, run: () => openOverview() }],
  // Next to the webhook lists: their row menus and detail pages lead to the policies.
  resourceActions: [
    {
      id: 'admission.openOverview',
      title: 'resourceActions.openOverview',
      icon: ICON,
      kinds: ['ValidatingWebhookConfiguration', 'MutatingWebhookConfiguration'],
      run: () => openOverview(),
    },
  ],
}
