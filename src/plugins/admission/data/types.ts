/** Shapes of the admission backend plugin (/api/plugins/admission), matching its JSON. */

export type EngineId = 'vap' | 'map' | 'kyverno' | 'gatekeeper'

/** A policy engine: whether the cluster serves it, and why its list failed. */
export interface AdmissionEngine {
  id: EngineId
  served: boolean
  apiVersion: string
  error?: string
  errorReason?: string
  errorParams?: Record<string, unknown>
}

/** Ready, NotReady, Unbound (an admission policy without bindings) or Unknown. */
export type PolicyState = 'Ready' | 'NotReady' | 'Unbound' | 'Unknown'

export interface AdmissionPolicy {
  engine: EngineId
  group: string
  resource: string
  kind: string
  apiVersion: string
  namespace: string
  name: string
  status: PolicyState
  message: string
  /** What a violation does: Deny/Warn/Audit, Enforce/Audit, deny/dryrun/warn. */
  actions: string[]
  rules: number
  targets: string[]
  bindings: number | null
  violations: number | null
  /** A ConstraintTemplate's constraints; null for other policies, and for a template whose constraints could not be listed. */
  constraints: number | null
  age: string
}

export interface AdmissionBinding {
  engine: EngineId
  resource: string
  kind: string
  apiVersion: string
  name: string
  policy: string
  actions: string[]
  paramRef: string
  /** Narrowed by matchResources (namespace or object selectors, rules). */
  scoped: boolean
  age: string
}

export interface AdmissionWebhook {
  /** The core catalog key: mutatingwebhookconfigurations or validatingwebhookconfigurations. */
  resource: string
  kind: string
  name: string
  webhooks: number
  failurePolicies: string[]
  targets: string[]
  age: string
}

export interface ReportSummary {
  namespace: string
  reports: number
  pass: number
  fail: number
  warn: number
  error: number
  skip: number
}

export interface AdmissionOverview {
  engines: AdmissionEngine[]
  policies: AdmissionPolicy[]
  bindings: AdmissionBinding[]
  webhooks: AdmissionWebhook[]
  /** Why a webhook configuration list failed; the webhooks of the other kind are still listed. */
  webhooksError?: string
  webhooksErrorReason?: string
  webhooksErrorParams?: Record<string, unknown>
  reports: ReportSummary[]
}

export interface PolicyRule {
  name: string
  type: string
  detail: string
  message: string
}

export interface PolicyViolation {
  namespace: string
  kind: string
  name: string
  message: string
  action: string
  rule?: string
}

export interface PolicyDetail extends AdmissionPolicy {
  ruleList: PolicyRule[]
  bindingList: AdmissionBinding[]
  constraintList: AdmissionPolicy[]
  violationList: PolicyViolation[]
  /** More violations were reported than the list holds. */
  truncated: boolean
}
