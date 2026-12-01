import { ApiError } from '@/data/apiClient'
import { delay, delayReject } from '@/data/mock/delay'
import { reasonError } from '@/data/reasonError'
import type { AdmissionProvider } from './provider'
import type {
  AdmissionBinding,
  AdmissionOverview,
  AdmissionPolicy,
  PolicyDetail,
  PolicyRule,
  PolicyViolation,
} from './types'

/**
 * Deterministic demo admission (design §0): a bound and an unbound
 * ValidatingAdmissionPolicy, a Kyverno ClusterPolicy with failed report
 * results and a namespaced Policy that is not ready, a Gatekeeper template
 * with a dry-run constraint and its violations, and the demo cluster's
 * cert-manager webhooks. MutatingAdmissionPolicies are not served.
 */

const NATIVE = 'admissionregistration.k8s.io'
const KYVERNO = 'kyverno.io'
const TEMPLATES = 'templates.gatekeeper.sh'
const CONSTRAINTS = 'constraints.gatekeeper.sh'

function policy(p: Partial<AdmissionPolicy> & Pick<AdmissionPolicy, 'engine' | 'group' | 'resource' | 'kind' | 'apiVersion' | 'name'>): AdmissionPolicy {
  return {
    namespace: '', status: 'Ready', message: '', actions: [], rules: 1, targets: [],
    bindings: null, violations: null, constraints: null, age: '30d', ...p,
  }
}

const BINDINGS: AdmissionBinding[] = [
  {
    engine: 'vap', resource: 'validatingadmissionpolicybindings', kind: 'ValidatingAdmissionPolicyBinding',
    apiVersion: `${NATIVE}/v1`, name: 'replica-limit-prod', policy: 'replica-limit', actions: ['Deny', 'Audit'],
    paramRef: '', scoped: true, age: '20d',
  },
]

const POLICIES: AdmissionPolicy[] = [
  policy({
    engine: 'vap', group: NATIVE, resource: 'validatingadmissionpolicies', kind: 'ValidatingAdmissionPolicy',
    apiVersion: `${NATIVE}/v1`, name: 'replica-limit', actions: ['Deny', 'Audit'], targets: ['apps/deployments'], bindings: 1, age: '20d',
  }),
  policy({
    engine: 'vap', group: NATIVE, resource: 'validatingadmissionpolicies', kind: 'ValidatingAdmissionPolicy',
    apiVersion: `${NATIVE}/v1`, name: 'disallow-latest-tag', status: 'Unbound', targets: ['pods'], bindings: 0, age: '3d',
    message: 'spec.validations[0].expression: no matching overload for _==_',
  }),
  policy({
    engine: 'kyverno', group: KYVERNO, resource: 'clusterpolicies', kind: 'ClusterPolicy', apiVersion: `${KYVERNO}/v1`,
    name: 'require-team-label', actions: ['Enforce'], rules: 2, targets: ['Pod', 'Deployment'], violations: 2, age: '45d',
  }),
  policy({
    engine: 'kyverno', group: KYVERNO, resource: 'policies', kind: 'Policy', apiVersion: `${KYVERNO}/v1`,
    namespace: 'shop', name: 'restrict-registries', status: 'NotReady', message: 'rule check-registry: invalid pattern',
    actions: ['Audit'], targets: ['Pod'], violations: 0, age: '2h',
  }),
  policy({
    engine: 'gatekeeper', group: TEMPLATES, resource: 'constrainttemplates', kind: 'ConstraintTemplate',
    apiVersion: `${TEMPLATES}/v1`, name: 'k8srequiredlabels', targets: ['K8sRequiredLabels'], constraints: 1, age: '61d',
  }),
  policy({
    engine: 'gatekeeper', group: CONSTRAINTS, resource: 'k8srequiredlabels', kind: 'K8sRequiredLabels',
    apiVersion: `${CONSTRAINTS}/v1beta1`, name: 'ns-must-have-owner', actions: ['dryrun'], targets: ['Namespace'], violations: 3, age: '61d',
  }),
]

const RULES: Record<string, PolicyRule[]> = {
  'replica-limit': [{ name: 'validations[0]', type: 'validation', detail: 'object.spec.replicas <= 5', message: 'at most 5 replicas' }],
  'disallow-latest-tag': [{ name: 'validations[0]', type: 'validation', detail: "object.spec.containers.all(c, !c.image.endsWith(':latest'))", message: '' }],
  'require-team-label': [
    { name: 'check-team', type: 'validate', detail: 'Pod, Deployment', message: 'Enforce: label team is required' },
    { name: 'add-default-team', type: 'mutate', detail: 'Deployment', message: '' },
  ],
  'restrict-registries': [{ name: 'check-registry', type: 'validate', detail: 'Pod', message: 'Audit: images must come from ghcr.io/acme' }],
  k8srequiredlabels: [{ name: 'admission.k8s.gatekeeper.sh', type: 'rego', detail: 'package k8srequiredlabels\n\nviolation[{"msg": msg}] { … }', message: '' }],
  'ns-must-have-owner': [],
}

const VIOLATIONS: Record<string, PolicyViolation[]> = {
  'require-team-label': [
    { namespace: 'shop', kind: 'Pod', name: 'shop-payments-79c6cd8b96-t2m8j', message: 'label team is required', action: 'fail', rule: 'check-team' },
    { namespace: 'default', kind: 'Deployment', name: 'nginx', message: 'label team is required', action: 'fail', rule: 'check-team' },
  ],
  'ns-must-have-owner': [
    { namespace: '', kind: 'Namespace', name: 'default', message: 'you must provide labels: {"owner"}', action: 'dryrun' },
    { namespace: '', kind: 'Namespace', name: 'monitoring', message: 'you must provide labels: {"owner"}', action: 'dryrun' },
    { namespace: '', kind: 'Namespace', name: 'shop', message: 'you must provide labels: {"owner"}', action: 'dryrun' },
  ],
}

const OVERVIEW: AdmissionOverview = {
  engines: [
    { id: 'vap', served: true, apiVersion: `${NATIVE}/v1` },
    { id: 'map', served: false, apiVersion: '' },
    { id: 'kyverno', served: true, apiVersion: `${KYVERNO}/v1` },
    { id: 'gatekeeper', served: true, apiVersion: `${TEMPLATES}/v1` },
  ],
  policies: POLICIES,
  bindings: BINDINGS,
  webhooks: [
    {
      resource: 'mutatingwebhookconfigurations', kind: 'MutatingWebhookConfiguration', name: 'cert-manager-webhook',
      webhooks: 1, failurePolicies: ['Fail'], targets: ['cert-manager/cert-manager-webhook'], age: '77d',
    },
    {
      resource: 'validatingwebhookconfigurations', kind: 'ValidatingWebhookConfiguration', name: 'cert-manager-webhook',
      webhooks: 2, failurePolicies: ['Fail'], targets: ['cert-manager/cert-manager-webhook'], age: '77d',
    },
  ],
  reports: [
    { namespace: 'default', reports: 3, pass: 5, fail: 1, warn: 1, error: 0, skip: 0 },
    { namespace: 'shop', reports: 7, pass: 14, fail: 1, warn: 0, error: 0, skip: 2 },
  ],
}

export function mockAdmission(): AdmissionProvider {
  return {
    getOverview: () => delay(OVERVIEW),
    getPolicy: (group, resource, name, namespace) => {
      if (group === NATIVE && resource === 'mutatingadmissionpolicies') {
        return delayReject(reasonError(503, 'capability_unavailable', 'admission.not_served', { group, resource }))
      }
      const p = POLICIES.find((x) => x.group === group && x.resource === resource && x.name === name && (!x.namespace || x.namespace === namespace))
      if (!p) return delayReject(new ApiError(404, 'kubernetes', `${resource}.${group} "${name}" not found`))
      const detail: PolicyDetail = {
        ...p,
        ruleList: RULES[name] ?? [],
        bindingList: BINDINGS.filter((b) => p.engine === b.engine && b.policy === name),
        constraintList: p.resource === 'constrainttemplates' ? POLICIES.filter((c) => c.group === CONSTRAINTS && p.targets.includes(c.kind)) : [],
        violationList: VIOLATIONS[name] ?? [],
        truncated: false,
      }
      return delay(detail)
    },
  }
}
