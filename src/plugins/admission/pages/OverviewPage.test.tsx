import { screen } from '@testing-library/react'
import { expect, it, vi } from 'vitest'
import { renderWithApp } from '@/test/render'
import { admissionData } from '../data'
import type { AdmissionOverview } from '../data/types'
import { OverviewPage } from './OverviewPage'

// Gatekeeper's constraints and the mutating webhooks could not be listed.
const partial: AdmissionOverview = {
  engines: [
    { id: 'vap', served: true, apiVersion: 'admissionregistration.k8s.io/v1' },
    { id: 'map', served: false, apiVersion: '' },
    { id: 'kyverno', served: false, apiVersion: '' },
    { id: 'gatekeeper', served: true, apiVersion: 'templates.gatekeeper.sh/v1', error: 'connection refused' },
  ],
  policies: [{
    engine: 'gatekeeper', group: 'templates.gatekeeper.sh', resource: 'constrainttemplates', kind: 'ConstraintTemplate',
    apiVersion: 'templates.gatekeeper.sh/v1', namespace: '', name: 'k8srequiredlabels', status: 'Ready', message: '',
    actions: [], rules: 1, targets: ['K8sRequiredLabels'], bindings: null, violations: null, constraints: null, age: '1d',
  }],
  bindings: [],
  webhooks: [{
    resource: 'validatingwebhookconfigurations', kind: 'ValidatingWebhookConfiguration', name: 'checks', webhooks: 1,
    failurePolicies: ['Fail'], targets: ['policy/webhook'], age: '1d',
  }],
  webhooksError: 'mutatingwebhookconfigurations.admissionregistration.k8s.io is forbidden',
  webhooksErrorReason: 'kubernetes.forbidden',
  webhooksErrorParams: { detail: 'mutatingwebhookconfigurations.admissionregistration.k8s.io is forbidden' },
  reports: [],
}

const tab = { id: 'admission-overview', kind: 'admission-overview', title: 'Admission' }

it('shows unknown counts and the failed webhook list instead of zeros', async () => {
  vi.spyOn(admissionData(), 'getOverview').mockResolvedValue(partial)
  renderWithApp(<OverviewPage tab={tab} />)

  const template = (await screen.findByText('k8srequiredlabels', { selector: 'td, td *' })).closest('tr') as HTMLElement
  expect(template.textContent).toContain('Constraints unknown')
  expect(template.textContent).not.toContain('0 constraints')
  // The validating webhooks are listed; why the mutating ones are missing is shown.
  expect(screen.getByText('checks', { selector: 'td, td *' })).toBeTruthy()
  expect(screen.getByText('mutatingwebhookconfigurations.admissionregistration.k8s.io is forbidden')).toBeTruthy()
  expect(screen.queryByText('No admission webhooks are configured.')).toBeNull()
})
