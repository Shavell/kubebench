import { openYamlTab } from '@/core/plugin/editorTabs'
import { useLayoutStore } from '@/core/store/layoutStore'
import type { EngineId } from './data/types'
import { NS, translate } from './i18n'

/**
 * Editor tabs of the admission plugin, and the tab kinds of the workloads
 * plugin it opens the webhook configurations in (design §7 tab kind
 * contract), so it never imports that plugin.
 */

export const TAB_KINDS = { overview: 'admission-overview', policy: 'admission-policy' } as const
export const ICON = 'law'

/** Id of the overview tab, of every engine or of one. */
export const overviewTabId = (engine?: EngineId) => `${TAB_KINDS.overview}:${engine ?? 'all'}`

/** The combined overview (webhooks and every engine), or one engine's policies. */
export function openOverview(engine?: EngineId): void {
  const titleKey = engine ? `engines.${engine}` : 'overview.title'
  useLayoutStore.getState().openTab({
    id: overviewTabId(engine), title: translate(titleKey), titleKey, titleNs: NS, icon: ICON,
    kind: TAB_KINDS.overview, props: { engine },
  })
}

export interface PolicyTabProps {
  group: string
  resource: string
  namespace: string
  name: string
}

export const policyTabId = (p: PolicyTabProps) => `${TAB_KINDS.policy}:${p.group}/${p.resource}/${p.namespace || '-'}/${p.name}`

export function openPolicy(p: PolicyTabProps): void {
  useLayoutStore.getState().openTab({
    id: policyTabId(p), title: p.name, icon: 'shield', kind: TAB_KINDS.policy,
    props: { group: p.group, resource: p.resource, namespace: p.namespace, name: p.name },
  })
}

/** Opens an object's YAML in the resource editor, where it can be edited (with the editor's permission gates). */
export function openYaml(apiVersion: string, kind: string, namespace: string, name: string): void {
  openYamlTab({ apiVersion, kind, namespace: namespace || undefined, name })
}

/** Opens a webhook configuration list of the resource browser (the workloads plugin's `generic-list`). */
export function openWebhookList(resourceKey: string): void {
  useLayoutStore.getState().openTab({
    id: `reslist:${resourceKey}`,
    title: translate(`webhooks.lists.${resourceKey}`),
    titleKey: `webhooks.lists.${resourceKey}`,
    titleNs: NS,
    icon: 'symbol-event',
    kind: 'generic-list',
    props: { resourceKey },
  })
}

/** Opens a webhook configuration's detail page (the workloads plugin's `generic-detail`). */
export function openWebhook(resourceKey: string, name: string): void {
  useLayoutStore.getState().openTab({
    id: `res:${resourceKey}:-/${name}`,
    title: name,
    icon: 'symbol-event',
    kind: 'generic-detail',
    props: { resourceKey, namespace: null, name },
  })
}
