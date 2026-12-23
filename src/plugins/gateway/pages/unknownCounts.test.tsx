import { screen } from '@testing-library/react'
import { expect, it, vi } from 'vitest'
import { renderWithApp } from '@/test/render'
import { gatewayData } from '../data'
import type { Gateway, GatewayClass } from '../data/types'
import { GatewayClassesPage } from './GatewayClassesPage'
import { GatewaysPage } from './GatewaysPage'

const edge: GatewayClass = {
  name: 'edge', controller: 'example.com/gateway', description: '', accepted: 'True', conditions: [], gateways: null, age: '1d',
}

const publicGateway: Gateway = {
  namespace: 'infra', name: 'public', class: 'edge', addresses: [], listeners: [], accepted: 'True', programmed: 'True',
  conditions: [], attachedRoutes: 2, routes: null, age: '1d',
}

const row = (name: string) => screen.getByText(name, { selector: 'td, td *' }).closest('tr') as HTMLElement

it('shows the Gateways of a class as unknown when they could not be listed', async () => {
  vi.spyOn(gatewayData(), 'listGatewayClasses').mockResolvedValue([edge])
  renderWithApp(<GatewayClassesPage />)
  await screen.findByText('edge', { selector: 'td, td *' })
  const cells = [...row('edge').querySelectorAll('td')].map((td) => td.textContent)
  expect(cells).toContain('Unknown')
  expect(cells).not.toContain('0')
})

it('shows the referencing routes as unknown when they could not be listed', async () => {
  vi.spyOn(gatewayData(), 'listGateways').mockResolvedValue([publicGateway])
  renderWithApp(<GatewaysPage />)
  await screen.findByText('public', { selector: 'td, td *' })
  expect(row('public').textContent).toContain('2 attached · referencing unknown')
})
