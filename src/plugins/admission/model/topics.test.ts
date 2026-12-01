import assert from 'node:assert/strict'
import { test } from 'node:test'
import type { AdmissionOverview } from '../data/types.ts'
import { actionTone, overviewTopics, stateTone, WEBHOOK_TOPICS } from './topics.ts'

test('overview topics follow the served engines and the constraint kinds seen', () => {
  assert.deepEqual(overviewTopics(null), WEBHOOK_TOPICS)
  const overview = {
    engines: [
      { id: 'vap', served: true, apiVersion: 'admissionregistration.k8s.io/v1' },
      { id: 'kyverno', served: false, apiVersion: '' },
      { id: 'gatekeeper', served: true, apiVersion: 'templates.gatekeeper.sh/v1' },
    ],
    policies: [{ group: 'constraints.gatekeeper.sh', resource: 'k8srequiredlabels' }],
    bindings: [], webhooks: [], reports: [],
  } as unknown as AdmissionOverview
  const topics = new Set(overviewTopics(overview))
  assert.ok(topics.has('validatingadmissionpolicybindings.admissionregistration.k8s.io'))
  assert.ok(topics.has('constrainttemplates.templates.gatekeeper.sh'))
  assert.ok(topics.has('k8srequiredlabels.constraints.gatekeeper.sh'))
  assert.ok(!topics.has('clusterpolicies.kyverno.io'))
})

test('tones of states and actions', () => {
  assert.deepEqual(['Ready', 'NotReady', 'Unbound', 'Unknown'].map((s) => stateTone(s as never)), ['success', 'error', 'warning', 'neutral'])
  assert.deepEqual(['Deny', 'Enforce', 'warn', 'dryrun', 'Audit'].map(actionTone), ['error', 'error', 'warning', 'neutral', 'neutral'])
})
