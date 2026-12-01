import assert from 'node:assert/strict'
import { describe, it } from 'node:test'
import type { AdmissionEngine, AdmissionOverview, AdmissionPolicy } from '../data/types.ts'
import { actionTone, overviewTopics, stateTone, WEBHOOK_TOPICS } from './topics.ts'

const overview = (engines: AdmissionEngine[], policies: Pick<AdmissionPolicy, 'group' | 'resource'>[] = []) =>
  ({ engines, policies, bindings: [], webhooks: [], reports: [] }) as unknown as AdmissionOverview

describe('overviewTopics', () => {
  it('no overview read yet', () => {
    assert.deepEqual(overviewTopics(null), ['mutatingwebhookconfigurations', 'validatingwebhookconfigurations'])
  })

  it('no served engines', () => {
    assert.deepEqual(overviewTopics(overview([{ id: 'kyverno', served: false, apiVersion: '' }])), WEBHOOK_TOPICS)
  })

  it('every engine served', () => {
    const engines: AdmissionEngine[] = (['vap', 'map', 'kyverno', 'gatekeeper'] as const).map((id) => ({ id, served: true, apiVersion: '' }))
    assert.deepEqual(overviewTopics(overview(engines)), [
      'mutatingwebhookconfigurations',
      'validatingwebhookconfigurations',
      'validatingadmissionpolicies.admissionregistration.k8s.io',
      'validatingadmissionpolicybindings.admissionregistration.k8s.io',
      'mutatingadmissionpolicies.admissionregistration.k8s.io',
      'mutatingadmissionpolicybindings.admissionregistration.k8s.io',
      'clusterpolicies.kyverno.io',
      'policies.kyverno.io',
      'constrainttemplates.templates.gatekeeper.sh',
    ])
  })

  it('a constraint kind seen, and a policy of a served engine already listed', () => {
    const engines: AdmissionEngine[] = [{ id: 'gatekeeper', served: true, apiVersion: 'templates.gatekeeper.sh/v1' }]
    const policies = [
      { group: 'constraints.gatekeeper.sh', resource: 'k8srequiredlabels' },
      { group: 'templates.gatekeeper.sh', resource: 'constrainttemplates' },
    ]
    assert.deepEqual(overviewTopics(overview(engines, policies)), [
      'mutatingwebhookconfigurations',
      'validatingwebhookconfigurations',
      'constrainttemplates.templates.gatekeeper.sh',
      'k8srequiredlabels.constraints.gatekeeper.sh',
    ])
  })
})

describe('stateTone', () => {
  it('Ready', () => {
    assert.equal(stateTone('Ready'), 'success')
  })

  it('NotReady', () => {
    assert.equal(stateTone('NotReady'), 'error')
  })

  it('Unbound', () => {
    assert.equal(stateTone('Unbound'), 'warning')
  })

  it('Unknown', () => {
    assert.equal(stateTone('Unknown'), 'neutral')
  })
})

describe('actionTone', () => {
  it('Deny', () => {
    assert.equal(actionTone('Deny'), 'error')
  })

  it('Enforce', () => {
    assert.equal(actionTone('Enforce'), 'error')
  })

  it('deny in lower case', () => {
    assert.equal(actionTone('deny'), 'error')
  })

  it('Warn', () => {
    assert.equal(actionTone('Warn'), 'warning')
  })

  it('a dry run', () => {
    assert.equal(actionTone('dryrun'), 'neutral')
  })

  it('Audit', () => {
    assert.equal(actionTone('Audit'), 'neutral')
  })

  it('an empty action', () => {
    assert.equal(actionTone(''), 'neutral')
  })
})
