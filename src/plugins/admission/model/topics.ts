import type { AdmissionOverview, EngineId, PolicyState } from '../data/types.ts'

/** The webhook configurations, which every cluster serves (core catalog keys, also their topics). */
export const WEBHOOK_TOPICS = ['mutatingwebhookconfigurations', 'validatingwebhookconfigurations']

/** The resources each engine's overview entries come from, as live-update topics (design §7.10). */
const ENGINE_TOPICS: Record<EngineId, string[]> = {
  vap: ['validatingadmissionpolicies.admissionregistration.k8s.io', 'validatingadmissionpolicybindings.admissionregistration.k8s.io'],
  map: ['mutatingadmissionpolicies.admissionregistration.k8s.io', 'mutatingadmissionpolicybindings.admissionregistration.k8s.io'],
  kyverno: ['clusterpolicies.kyverno.io', 'policies.kyverno.io'],
  gatekeeper: ['constrainttemplates.templates.gatekeeper.sh'],
}

/**
 * Topics of the overview: the webhooks, the resources of the engines the
 * cluster serves, and each Gatekeeper constraint kind seen so far (known
 * once the overview was read).
 */
export function overviewTopics(overview: AdmissionOverview | null): string[] {
  const topics = new Set(WEBHOOK_TOPICS)
  for (const e of overview?.engines ?? []) {
    if (e.served) ENGINE_TOPICS[e.id].forEach((t) => topics.add(t))
  }
  for (const p of overview?.policies ?? []) topics.add(`${p.resource}.${p.group}`)
  return [...topics]
}

/** Badge tone of a policy state. */
export function stateTone(state: PolicyState): 'success' | 'error' | 'warning' | 'neutral' {
  switch (state) {
    case 'Ready':
      return 'success'
    case 'NotReady':
      return 'error'
    case 'Unbound':
      return 'warning'
  }
  return 'neutral'
}

/** Badge tone of a violation action: blocking actions stand out. */
export function actionTone(action: string): 'error' | 'warning' | 'neutral' {
  switch (action.toLowerCase()) {
    case 'deny':
    case 'enforce':
      return 'error'
    case 'warn':
      return 'warning'
  }
  return 'neutral'
}
