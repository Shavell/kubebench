import { describe, expect, it } from 'vitest'
import { crds } from './mockCrds'
import { createMockProviders } from './index'

const { crd } = createMockProviders()

describe('mock getCrd', () => {
  it('reads one definition by name, as the list describes it', async () => {
    expect(await crd.getCrd('certificates.cert-manager.io')).toEqual(crds.find((c) => c.name === 'certificates.cert-manager.io'))
  })

  it('rejects an unknown definition as the API does', async () => {
    await expect(crd.getCrd('missing.example.test')).rejects.toMatchObject({ status: 404, code: 'kubernetes' })
  })
})
