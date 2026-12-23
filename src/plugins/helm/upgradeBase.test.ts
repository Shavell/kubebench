import assert from 'node:assert/strict'
import { test } from 'node:test'
import { upgradeBase } from './upgradeBase.ts'

const rev = (revision: number, status: string) => ({
  revision,
  status,
  updated: '',
  description: '',
  chart: 'demo',
  chartVersion: `0.${revision}.0`,
  appVersion: '1',
})
const release = (...history: ReturnType<typeof rev>[]) => ({ ...history[0], name: 'web', namespace: 'shop', history })

test('upgradeBase follows the revision Helm upgrades from', () => {
  // Newest first, as GET /releases/{ns}/{name} lists the history.
  assert.equal(upgradeBase(release(rev(2, 'deployed'), rev(1, 'superseded'))).revision, 2)
  assert.equal(upgradeBase(release(rev(3, 'failed'), rev(2, 'deployed'), rev(1, 'superseded'))).revision, 2)
  assert.equal(upgradeBase(release(rev(4, 'failed'), rev(3, 'failed'), rev(2, 'deployed'))).revision, 2)
  assert.equal(upgradeBase(release(rev(1, 'failed'))).revision, 1)
  assert.equal(upgradeBase(release(rev(2, 'failed'), rev(1, 'superseded'))).revision, 2)
  // A pending latest revision: Helm refuses the upgrade; the page shows the latest.
  assert.equal(upgradeBase(release(rev(3, 'pending-upgrade'), rev(2, 'deployed'))).revision, 3)
})

test('upgradeBase uses the latest revision without a history', () => {
  const base = upgradeBase({ chart: 'demo', chartVersion: '1.0.0', appVersion: '1', revision: 2, status: 'failed', updated: '', description: '' })
  assert.deepEqual([base.revision, base.status, base.chartVersion], [2, 'failed', '1.0.0'])
})
